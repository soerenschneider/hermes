package sqlite

import (
	"context"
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
