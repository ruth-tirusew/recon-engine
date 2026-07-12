package api

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/crypto"
	"github.com/kifiya/recon/internal/models"
)

type profileRequest struct {
	Name                       string                    `json:"name"`
	BaseURL                    string                    `json:"base_url"`
	AuthMode                   models.AuthMode           `json:"auth_mode"`
	Basic                      *models.BasicCredentials  `json:"basic,omitempty"`
	OAuth2                     *models.OAuth2Credentials `json:"oauth2,omitempty"`
	FineractTenantID           string                    `json:"fineract_tenant_id"`
	GLPostingLagThresholdHours json.Number               `json:"gl_posting_lag_threshold_hours"`
	DayDriftToleranceDays      json.Number               `json:"day_drift_tolerance_days"`
	ReconExclusions            models.ReconExclusions    `json:"recon_exclusions"`
}

func (s *Server) getProfile(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	p, err := s.store.GetConnectionProfile(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) updateProfile(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	existing, err := s.store.GetConnectionProfile(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}

	var req profileRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("name is required"))
		return
	}
	if req.BaseURL == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("base_url is required"))
		return
	}
	if req.FineractTenantID == "" {
		req.FineractTenantID = "default"
	}
	if req.AuthMode == "" {
		req.AuthMode = existing.AuthMode
	}

	lag := parsePositiveInt(req.GLPostingLagThresholdHours, existing.GLPostingLagThresholdHours)
	drift := parsePositiveInt(req.DayDriftToleranceDays, existing.DayDriftToleranceDays)

	existingCreds, err := s.store.GetConnectionProfileCredentials(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	credsEncrypted, updateCreds, err := s.resolveProfileCredentials(existing.AuthMode, req, existingCreds)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	p, err := s.store.UpdateConnectionProfile(r.Context(), id, req.Name, req.BaseURL, req.AuthMode, credsEncrypted, req.FineractTenantID, lag, drift, req.ReconExclusions, updateCreds)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) resolveProfileCredentials(existingAuth models.AuthMode, req profileRequest, existingEncrypted []byte) ([]byte, bool, error) {
	authMode := req.AuthMode
	if authMode == "" {
		authMode = existingAuth
	}

	switch authMode {
	case models.AuthBasic:
		if req.Basic == nil {
			if authMode != existingAuth {
				return nil, false, fmt.Errorf("basic credentials required when changing auth mode")
			}
			return existingEncrypted, false, nil
		}
		if req.Basic.Password != "" {
			if req.Basic.Username == "" {
				return nil, false, fmt.Errorf("username is required when updating password")
			}
			credsJSON, _ := json.Marshal(req.Basic)
			encrypted, err := crypto.Encrypt(string(credsJSON), s.cfg.EncryptionKey)
			return encrypted, true, err
		}
		if req.Basic.Username != "" {
			merged, err := mergeBasicCredentials(existingEncrypted, s.cfg.EncryptionKey, req.Basic.Username)
			return merged, true, err
		}
		if authMode != existingAuth {
			return nil, false, fmt.Errorf("basic credentials required when changing auth mode")
		}
		return existingEncrypted, false, nil

	case models.AuthOAuth2Keycloak:
		if req.OAuth2 == nil {
			if authMode != existingAuth {
				return nil, false, fmt.Errorf("oauth2 credentials required when changing auth mode")
			}
			return existingEncrypted, false, nil
		}
		if req.OAuth2.ClientID == "" && req.OAuth2.ClientSecret == "" {
			if authMode != existingAuth {
				return nil, false, fmt.Errorf("oauth2 credentials required when changing auth mode")
			}
			return existingEncrypted, false, nil
		}
		if req.OAuth2.ClientID == "" || req.OAuth2.ClientSecret == "" {
			merged, err := mergeOAuth2Credentials(existingEncrypted, s.cfg.EncryptionKey, req.OAuth2)
			return merged, true, err
		}
		credsJSON, _ := json.Marshal(req.OAuth2)
		encrypted, err := crypto.Encrypt(string(credsJSON), s.cfg.EncryptionKey)
		return encrypted, true, err

	default:
		return nil, false, fmt.Errorf("invalid auth mode")
	}
}

func mergeBasicCredentials(existingEncrypted []byte, key, username string) ([]byte, error) {
	plain, err := crypto.Decrypt(existingEncrypted, key)
	if err != nil {
		return nil, fmt.Errorf("could not read existing credentials")
	}
	var creds models.BasicCredentials
	if err := json.Unmarshal([]byte(plain), &creds); err != nil {
		return nil, err
	}
	creds.Username = username
	credsJSON, _ := json.Marshal(creds)
	return crypto.Encrypt(string(credsJSON), key)
}

func mergeOAuth2Credentials(existingEncrypted []byte, key string, incoming *models.OAuth2Credentials) ([]byte, error) {
	plain, err := crypto.Decrypt(existingEncrypted, key)
	if err != nil {
		return nil, fmt.Errorf("could not read existing credentials")
	}
	var creds models.OAuth2Credentials
	if err := json.Unmarshal([]byte(plain), &creds); err != nil {
		return nil, err
	}
	if incoming.TokenURL != "" {
		creds.TokenURL = incoming.TokenURL
	}
	if incoming.ClientID != "" {
		creds.ClientID = incoming.ClientID
	}
	if incoming.ClientSecret != "" {
		creds.ClientSecret = incoming.ClientSecret
	}
	if incoming.Realm != "" {
		creds.Realm = incoming.Realm
	}
	credsJSON, _ := json.Marshal(creds)
	return crypto.Encrypt(string(credsJSON), key)
}

func (s *Server) encryptProfileCredentials(req profileRequest) ([]byte, error) {
	switch req.AuthMode {
	case models.AuthBasic:
		if req.Basic == nil || req.Basic.Username == "" || req.Basic.Password == "" {
			return nil, fmt.Errorf("basic credentials required")
		}
		credsJSON, _ := json.Marshal(req.Basic)
		return crypto.Encrypt(string(credsJSON), s.cfg.EncryptionKey)
	case models.AuthOAuth2Keycloak:
		if req.OAuth2 == nil || req.OAuth2.ClientID == "" || req.OAuth2.ClientSecret == "" {
			return nil, fmt.Errorf("oauth2 credentials required")
		}
		credsJSON, _ := json.Marshal(req.OAuth2)
		return crypto.Encrypt(string(credsJSON), s.cfg.EncryptionKey)
	default:
		return nil, fmt.Errorf("invalid auth mode")
	}
}
