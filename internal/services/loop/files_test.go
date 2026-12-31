package loop

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"

	"github.com/dmalykh/fabrk/internal/core"
	"github.com/dmalykh/fabrk/internal/core/model"
)

// closedStore gives no requests while it is closed.
type closedStore struct {
	core.StateStore
	closed atomic.Bool
	asked  atomic.Int32
}

func (s *closedStore) TakeRequests(ctx context.Context) ([]model.Request, error) {
	s.asked.Add(1)
	if s.closed.Load() {
		return nil, errors.New("operation not permitted")
	}
	return s.StateStore.TakeRequests(ctx)
}

func TestTroubleWithItsFiles(t *testing.T) {
	f := newFixture(t)
	log := &lines{}
	f.log = log
	loop := f.loop()
	store := &closedStore{StateStore: f.store}
	loop.state = store
	store.closed.Store(true)
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() { ended <- loop.Run(ctx, f.cfg, nil) }()

	eventually(t, func() bool { return store.asked.Load() > 5 })
	assert.Equal(t, "the requests cannot be read: operation not permitted", loop.Trouble())
	store.closed.Store(false)
	eventually(t, func() bool { return loop.Trouble() == "" })
	cancel()
	select {
	case err := <-ended:
		assert.NoError(t, err)
	case <-time.After(soon):
		t.Fatal("the loop does not end")
	}
	assert.Equal(t, 1, lo.CountBy(log.all(), func(line string) bool {
		return strings.Contains(line, "the requests cannot be read") && !strings.Contains(line, "works again")
	}), "not at every tick")
}
