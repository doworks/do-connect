package database

import (
	"github.com/shridarpatil/whatomate/internal/crypto"
	"github.com/shridarpatil/whatomate/internal/models"
	"gorm.io/gorm"
)

// EncryptPlainAccountSecrets encrypts any WhatsApp account token, app secret or
// PIN still stored in plain text (an older account update saved them that
// way). It does nothing without an encryption key, and values that are already
// encrypted are left alone, so running it again is harmless. It returns how
// many accounts were changed.
func EncryptPlainAccountSecrets(db *gorm.DB, key string) (int, error) {
	if key == "" {
		return 0, nil
	}
	var accounts []models.WhatsAppAccount
	if err := db.Unscoped().Select("id", "access_token", "app_secret", "pin").Find(&accounts).Error; err != nil {
		return 0, err
	}
	changed := 0
	for _, account := range accounts {
		token, secret, pin := account.AccessToken, account.AppSecret, account.Pin
		if err := crypto.EncryptFields(key, &token, &secret, &pin); err != nil {
			return changed, err
		}
		if token == account.AccessToken && secret == account.AppSecret && pin == account.Pin {
			continue
		}
		if err := db.Unscoped().Model(&models.WhatsAppAccount{}).Where("id = ?", account.ID).
			UpdateColumns(map[string]any{"access_token": token, "app_secret": secret, "pin": pin}).Error; err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}
