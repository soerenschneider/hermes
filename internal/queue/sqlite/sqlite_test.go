package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/soerenschneider/hermes/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewSQLiteQueue(t *testing.T) {
	db, err := New(filepath.Join(t.TempDir(), "hermes.sqlite"))
	if err != nil {
		t.Fatal(err)
	}

	item := domain.Notification{
		ServiceId: "svc",
		Subject:   "subject",
		Message:   "message message message",
	}
	ctx := context.Background()

	isEmpty, err := db.IsEmpty(ctx)
	assert.NoError(t, err)
	assert.Equal(t, true, isEmpty)

	if err := db.Offer(ctx, item); err != nil {
		t.Fatal(err)
	}

	isEmpty, err = db.IsEmpty(ctx)
	assert.NoError(t, err)
	assert.Equal(t, false, isEmpty)

	read, err := db.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}

	assert.Equal(t, item.Message, read.Message)
	assert.Equal(t, item.Subject, read.Subject)
	assert.Equal(t, item.ServiceId, read.ServiceId)
	assert.True(t, time.Since(read.Inserted) < 5*time.Second)

	isEmpty, err = db.IsEmpty(ctx)
	assert.NoError(t, err)
	assert.Equal(t, true, isEmpty)
}

func TestSQLiteQueue_ConcurrentOffer(t *testing.T) {
	for name, path := range map[string]string{
		"memory": ":memory:",
		"file":   filepath.Join(t.TempDir(), "hermes.sqlite"),
	} {
		t.Run(name, func(t *testing.T) {
			db, err := New(path)
			require.NoError(t, err)

			const items = 50
			ctx := context.Background()
			errs := make(chan error, items)
			var wg sync.WaitGroup
			for i := 0; i < items; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					errs <- db.Offer(ctx, domain.Notification{
						ServiceId: "svc",
						Subject:   "subject",
						Message:   fmt.Sprintf("message %d", i),
					})
				}()
			}
			wg.Wait()
			close(errs)
			for err := range errs {
				require.NoError(t, err)
			}

			cnt, err := db.GetMessageCount(ctx)
			require.NoError(t, err)
			assert.Equal(t, int64(items), cnt)
		})
	}
}

// Retry dates carry the local UTC offset. They must be compared as instants with the
// database's UTC clock, not as strings, otherwise retries run hours late east of UTC
// and hours early west of it.
func TestSQLiteQueue_RetryDateTimezones(t *testing.T) {
	ctx := context.Background()
	for _, offsetHours := range []int{-10, -1, 0, 1, 5, 14} {
		loc := time.FixedZone("test", offsetHours*3600)
		t.Run(loc.String()+fmt.Sprint(offsetHours), func(t *testing.T) {
			db, err := New(":memory:")
			require.NoError(t, err)

			require.NoError(t, db.Offer(ctx, domain.Notification{
				ServiceId: "svc", Subject: "due", Message: "due",
				RetryDate: time.Now().Add(-time.Minute).In(loc),
			}))
			require.NoError(t, db.Offer(ctx, domain.Notification{
				ServiceId: "svc", Subject: "later", Message: "later",
				RetryDate: time.Now().Add(30 * time.Minute).In(loc),
			}))

			read, err := db.Get(ctx)
			require.NoError(t, err)
			assert.Equal(t, "due", read.Subject)

			_, err = db.Get(ctx)
			require.ErrorIs(t, err, sql.ErrNoRows, "message scheduled in 30 minutes must not be returned yet")
		})
	}
}
