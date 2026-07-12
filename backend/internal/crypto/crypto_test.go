package crypto_test

import (
	"testing"

	"github.com/kifiya/recon/internal/crypto"
)

func TestEncryptDecrypt(t *testing.T) {
	key := "test-encryption-key-32-bytes!!"
	plain := `{"username":"admin","password":"secret"}`
	enc, err := crypto.Encrypt(plain, key)
	if err != nil {
		t.Fatal(err)
	}
	dec, err := crypto.Decrypt(enc, key)
	if err != nil {
		t.Fatal(err)
	}
	if dec != plain {
		t.Fatalf("got %q want %q", dec, plain)
	}
}
