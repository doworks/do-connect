package demo_test

import (
	"os"
	"testing"

	"github.com/shridarpatil/whatomate/internal/demo"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestRecipient(t *testing.T) {
	db := testutil.SetupTestDB(t)
	org := testutil.CreateTestOrganization(t, db)
	contact := testutil.CreateTestContact(t, db, org.ID)
	require.NoError(t, db.Model(&models.Contact{}).Where("id = ?", contact.ID).
		Update("tags", models.JSONBArray{"Demo patient"}).Error)

	assert.Nil(t, demo.Recipient(db, "", false), "no tag: off")
	assert.Nil(t, demo.Recipient(db, "Demo patient", true), "ignored on a shared server")

	check := demo.Recipient(db, "Demo patient", false)
	require.NotNil(t, check)
	assert.True(t, check(contact.PhoneNumber))
	assert.False(t, check("+999 000 111"))
}

func TestTaggedNumbers_DatabaseErrorSendsAsUsual(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	check := demo.TaggedNumbers(db, "Demo patient")
	require.NoError(t, sqlDB.Close())
	assert.False(t, check("97333112233"))
}
