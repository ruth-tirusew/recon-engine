package api

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/crypto"
	"github.com/kifiya/recon/internal/fineract"
	"github.com/kifiya/recon/internal/models"
)

func (s *Server) ensureFineractClientForBatch(ctx context.Context, batchID uuid.UUID) error {
	if s.fineractClient != nil {
		return nil
	}
	batch, err := s.store.GetBatch(ctx, batchID)
	if err != nil {
		return err
	}
	if batch.ConnectionProfileID == nil {
		return fmt.Errorf("no connection profile configured for batch")
	}
	return s.bootstrapFineractClient(ctx, *batch.ConnectionProfileID)
}

func (s *Server) bootstrapFineractClient(ctx context.Context, profileID uuid.UUID) error {
	if s.fineractClient != nil {
		return nil
	}
	profile, err := s.store.GetConnectionProfile(ctx, profileID)
	if err != nil {
		return fmt.Errorf("connection profile not found")
	}
	encrypted, err := s.store.GetConnectionProfileCredentials(ctx, profileID)
	if err != nil {
		return err
	}
	plain, err := crypto.Decrypt(encrypted, s.cfg.EncryptionKey)
	if err != nil {
		return err
	}

	var auth fineract.Authenticator
	switch profile.AuthMode {
	case models.AuthBasic:
		var creds models.BasicCredentials
		if err := json.Unmarshal([]byte(plain), &creds); err != nil {
			return err
		}
		auth = fineract.BasicAuth{Username: creds.Username, Password: creds.Password}
	case models.AuthOAuth2Keycloak:
		var creds models.OAuth2Credentials
		if err := json.Unmarshal([]byte(plain), &creds); err != nil {
			return err
		}
		auth = fineract.NewOAuth2Auth(creds.TokenURL, creds.ClientID, creds.ClientSecret, creds.Realm)
	default:
		return fmt.Errorf("unsupported auth mode")
	}

	client := fineract.NewClient(profile.BaseURL, profile.FineractTenantID, auth)
	s.SetFineractClient(client)
	return nil
}
