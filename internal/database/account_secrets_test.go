package database_test

import (
	"testing"

	"github.com/shridarpatil/whatomate/internal/crypto"
	"github.com/shridarpatil/whatomate/internal/database"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEncryptPlainAccountSecrets(t *testing.T) {
	db := testutil.SetupTestDB(t)
	key := "this-is-a-32-character-test-key-XX"
	org := testutil.CreateTestOrganization(t, db)

	plain := testutil.CreateTestWhatsAppAccount(t, db, org.ID)
	require.NoError(t, db.Model(&models.WhatsAppAccount{}).Where("id = ?", plain.ID).
		Updates(map[string]any{"access_token": "plain-token", "app_secret": "plain-secret"}).Error)

	already := testutil.CreateTestWhatsAppAccount(t, db, org.ID)
	encToken, err := crypto.Encrypt("enc-token", key)
	require.NoError(t, err)
	require.NoError(t, db.Model(&models.WhatsAppAccount{}).Where("id = ?", already.ID).
		Updates(map[string]any{"access_token": encToken, "app_secret": ""}).Error)

	changed, err := database.EncryptPlainAccountSecrets(db, key)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, changed, 1)

	var got models.WhatsAppAccount
	require.NoError(t, db.Where("id = ?", plain.ID).First(&got).Error)
	assert.True(t, crypto.IsEncrypted(got.AccessToken))
	assert.True(t, crypto.IsEncrypted(got.AppSecret))
	got.DecryptSecrets(key)
	assert.Equal(t, "plain-token", got.AccessToken)
	assert.Equal(t, "plain-secret", got.AppSecret)

	var kept models.WhatsAppAccount
	require.NoError(t, db.Where("id = ?", already.ID).First(&kept).Error)
	assert.Equal(t, encToken, kept.AccessToken, "an encrypted token is not encrypted twice")
	assert.Equal(t, "", kept.AppSecret, "an empty secret stays empty")

	// Without a key nothing happens.
	n, err := database.EncryptPlainAccountSecrets(db, "")
	require.NoError(t, err)
	assert.Equal(t, 0, n)
}
