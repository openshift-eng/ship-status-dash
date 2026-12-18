package repositories

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"ship-status-dash/pkg/types"
)

func TestUpsertComponentReportPingConflict(t *testing.T) {
	for _, tc := range []struct {
		name        string
		offset      time.Duration
		softDeleted bool
	}{
		{name: "stale", offset: -time.Minute},
		{name: "equal"},
		{name: "newer", offset: time.Minute},
		{name: "soft deleted", offset: time.Minute, softDeleted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			require.NoError(t, err)
			pool, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, pool.Close()) })
			require.NoError(t, db.AutoMigrate(&types.ComponentReportPing{}))

			stamp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			ping := types.ComponentReportPing{
				Model:            gorm.Model{UpdatedAt: stamp},
				ComponentName:    "component",
				SubComponentName: "sub",
				Time:             stamp,
				PersistedAt:      &stamp,
			}
			require.NoError(t, db.Create(&ping).Error)
			if tc.softDeleted {
				require.NoError(t, db.Delete(&ping).Error)
			}

			repository := NewGORMComponentPingRepository(db)
			err = repository.UpsertComponentReportPing(ping.ComponentName, ping.SubComponentName, stamp.Add(tc.offset))
			if tc.softDeleted {
				require.ErrorIs(t, err, gorm.ErrRecordNotFound)
				live, err := repository.GetLastPingTime(ping.ComponentName, ping.SubComponentName)
				require.NoError(t, err)
				require.Nil(t, live)
			} else {
				require.NoError(t, err)
			}

			var stored types.ComponentReportPing
			require.NoError(t, db.Unscoped().First(&stored, ping.ID).Error)
			require.Equal(t, tc.softDeleted, stored.DeletedAt.Valid)
			require.NotNil(t, stored.PersistedAt)
			require.WithinDuration(t, stamp, *stored.PersistedAt, 0)
			if !tc.softDeleted && tc.offset > 0 {
				require.WithinDuration(t, stamp.Add(tc.offset), stored.Time, 0)
			} else {
				require.WithinDuration(t, stamp, stored.Time, 0)
				require.WithinDuration(t, stamp, stored.UpdatedAt, 0)
			}
		})
	}
}
