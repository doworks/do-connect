package database_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/database"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func indexExists(t *testing.T, db *gorm.DB, name string) bool {
	t.Helper()
	var n int64
	require.NoError(t, db.Raw(`SELECT count(*) FROM pg_indexes WHERE tablename = 'whatsapp_accounts' AND indexname = ?`, name).Scan(&n).Error)
	return n > 0
}

func waAccount(t *testing.T, db *gorm.DB, orgID uuid.UUID, name, phoneID string, created time.Time) *models.WhatsAppAccount {
	t.Helper()
	acc := &models.WhatsAppAccount{
		BaseModel:      models.BaseModel{ID: uuid.New(), CreatedAt: created},
		OrganizationID: orgID, Name: name, PhoneID: phoneID, BusinessID: "waba", AccessToken: "tok", Status: "active",
	}
	require.NoError(t, db.Create(acc).Error)
	return acc
}

// A live server with duplicate numbers keeps starting: deleted duplicates give
// the number up, live ones are reported and the index waits until they're gone.
func TestEnsureWhatsAppAccountIndexes_CopesWithDuplicates(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanAll(t, db)
	// Names per organisation first, then the state of a server from before the fix.
	database.EnsureWhatsAppAccountIndexes(db)
	require.NoError(t, db.Exec(`DROP INDEX IF EXISTS idx_whatsapp_accounts_phone_id`).Error)
	t.Cleanup(func() {
		// Other packages' tests share this database and create accounts freely.
		db.Exec(`DROP INDEX IF EXISTS idx_whatsapp_accounts_phone_id`)
		testutil.TruncateTables(db)
	})

	orgA := testutil.CreateTestOrganization(t, db)
	orgB := testutil.CreateTestOrganization(t, db)
	orgC := testutil.CreateTestOrganization(t, db)
	now := time.Now()
	oldest := waAccount(t, db, orgA.ID, "main", "111", now.Add(-3*time.Hour))
	newer := waAccount(t, db, orgB.ID, "main", "111", now.Add(-2*time.Hour))
	deleted := waAccount(t, db, orgC.ID, "old", "111", now.Add(-4*time.Hour))
	require.NoError(t, db.Delete(deleted).Error)
	// Two deleted copies of a number: the older keeps it.
	gone1 := waAccount(t, db, orgA.ID, "gone1", "222", now.Add(-2*time.Hour))
	gone2 := waAccount(t, db, orgB.ID, "gone2", "222", now.Add(-time.Hour))
	require.NoError(t, db.Delete(gone1).Error)
	require.NoError(t, db.Delete(gone2).Error)

	warnings := database.EnsureWhatsAppAccountIndexes(db)
	require.NotEmpty(t, warnings)
	joined := strings.Join(warnings, "\n")
	assert.Contains(t, joined, "111")
	assert.Contains(t, joined, oldest.ID.String())
	assert.Contains(t, joined, newer.ID.String())
	assert.Less(t, strings.Index(joined, oldest.ID.String()), strings.Index(joined, newer.ID.String()), "the oldest is listed first")
	assert.False(t, indexExists(t, db, "idx_whatsapp_accounts_phone_id"))

	phoneOf := func(id uuid.UUID) string {
		var acc models.WhatsAppAccount
		require.NoError(t, db.Unscoped().First(&acc, "id = ?", id).Error)
		return acc.PhoneID
	}
	assert.True(t, strings.HasPrefix(phoneOf(deleted.ID), "released:"))
	assert.Equal(t, "111", phoneOf(oldest.ID))
	assert.Equal(t, "111", phoneOf(newer.ID), "live duplicates keep working")
	assert.Equal(t, "222", phoneOf(gone1.ID))
	assert.True(t, strings.HasPrefix(phoneOf(gone2.ID), "released:"))

	// Once the admin removes the newer duplicate, the next start-up adds the index.
	require.NoError(t, db.Delete(newer).Error)
	assert.Empty(t, database.EnsureWhatsAppAccountIndexes(db))
	assert.True(t, indexExists(t, db, "idx_whatsapp_accounts_phone_id"))
	// Deleted rows count too.
	err := db.Create(&models.WhatsAppAccount{BaseModel: models.BaseModel{ID: uuid.New()},
		OrganizationID: orgC.ID, Name: "again", PhoneID: "222", BusinessID: "w", AccessToken: "t"}).Error
	assert.Error(t, err)
}

// Account names are unique per organisation, not across the server.
func TestEnsureWhatsAppAccountIndexes_NamesUniquePerOrganisation(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanAll(t, db)
	t.Cleanup(func() {
		db.Exec(`DROP INDEX IF EXISTS idx_whatsapp_accounts_phone_id`)
		testutil.TruncateTables(db)
	})
	// As on servers migrated before the fix.
	require.NoError(t, db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_wa_org_name ON whatsapp_accounts(name)`).Error)

	database.EnsureWhatsAppAccountIndexes(db)
	assert.False(t, indexExists(t, db, "idx_wa_org_name"))
	assert.True(t, indexExists(t, db, "idx_whatsapp_accounts_org_name"))

	orgA := testutil.CreateTestOrganization(t, db)
	orgB := testutil.CreateTestOrganization(t, db)
	waAccount(t, db, orgA.ID, "Main", "301", time.Now())
	waAccount(t, db, orgB.ID, "Main", "302", time.Now())
	err := db.Create(&models.WhatsAppAccount{BaseModel: models.BaseModel{ID: uuid.New()},
		OrganizationID: orgA.ID, Name: "Main", PhoneID: "303", BusinessID: "w", AccessToken: "t"}).Error
	assert.Error(t, err, "a name stays unique within one organisation")
}
