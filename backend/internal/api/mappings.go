package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kifiya/recon/internal/ingestion"
	"github.com/kifiya/recon/internal/models"
)

// mappingAuto in an upload form field forces built-in header detection even
// when the source has a default mapping.
const mappingAuto = "auto"

func (s *Server) mappingSchema(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, ingestion.Schemas())
}

func (s *Server) listMappings(w http.ResponseWriter, r *http.Request) {
	mappings, err := s.store.ListColumnMappings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, mappings)
}

func (s *Server) getMapping(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	m, err := s.store.GetColumnMapping(r.Context(), id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) createMapping(w http.ResponseWriter, r *http.Request) {
	s.saveMapping(w, r, uuid.Nil)
}

func (s *Server) updateMapping(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if _, err := s.store.GetColumnMapping(r.Context(), id); err != nil {
		writeStoreError(w, err)
		return
	}
	s.saveMapping(w, r, id)
}

func (s *Server) saveMapping(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	var m models.ColumnMapping
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	m.ID = id
	m.Name = strings.TrimSpace(m.Name)
	if err := ingestion.ValidateMapping(&m); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	saved, err := s.store.SaveColumnMapping(r.Context(), &m)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	status := http.StatusOK
	if id == uuid.Nil {
		status = http.StatusCreated
	}
	writeJSON(w, status, saved)
}

func (s *Server) deleteMapping(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.DeleteColumnMapping(r.Context(), id); err != nil {
		writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// resolveUploadMapping picks the mapping for one uploaded file: an explicit
// mapping ID from the form, "auto" for built-in detection, or (when the field
// is omitted) the source's default mapping if one is set.
func (s *Server) resolveUploadMapping(ctx context.Context, r *http.Request, field string, source models.RowSource) (*models.ColumnMapping, error) {
	raw := strings.TrimSpace(r.FormValue(field))
	switch raw {
	case mappingAuto:
		return nil, nil
	case "":
		return s.store.GetDefaultColumnMapping(ctx, source)
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: invalid mapping id", field)
	}
	m, err := s.store.GetColumnMapping(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%s: mapping not found", field)
	}
	if err != nil {
		return nil, err
	}
	if m.Source != source {
		return nil, fmt.Errorf("%s: mapping %q is for %s files", field, m.Name, m.Source)
	}
	return m, nil
}

func mappingID(m *models.ColumnMapping) *uuid.UUID {
	if m == nil {
		return nil
	}
	return &m.ID
}

// writeStoreError maps not-found and unique-violation errors to 404/409.
func writeStoreError(w http.ResponseWriter, err error) {
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		writeError(w, http.StatusNotFound, fmt.Errorf("not found"))
	case errors.As(err, &pgErr) && pgErr.Code == "23505":
		writeError(w, http.StatusConflict, fmt.Errorf("a record with that name already exists"))
	default:
		writeError(w, http.StatusInternalServerError, err)
	}
}

// InitDefaultMappings seeds the built-in export layouts as editable default
// mappings when no mappings exist yet.
func (s *Server) InitDefaultMappings(ctx context.Context) error {
	existing, err := s.store.ListColumnMappings(ctx)
	if err != nil {
		return err
	}
	if len(existing) > 0 {
		return nil
	}
	for _, m := range ingestion.BuiltinMappings() {
		m := m
		m.IsDefault = true
		if _, err := s.store.SaveColumnMapping(ctx, &m); err != nil {
			return err
		}
	}
	return nil
}
