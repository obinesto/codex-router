package intelligence

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"codex-router/internal/atomicfile"
)

type window struct {
	Until    time.Time
	Requests int
	Tokens   int
}

type limit struct {
	Until     time.Time
	Remaining int
}

type health struct {
	Minute, Day      window
	Requests, Tokens limit
	Blocked          time.Time
	Reason           string
	Changed          time.Time
}

type state struct {
	Providers map[string]health
	Active    string
	Failover  string
	Fallback  bool
	Recovery  bool
	Updated   time.Time
}

type store struct{ directory string }

func userStore() store {
	dir, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(dir) {
		return store{}
	}
	return store{filepath.Join(dir, "codex-router", "intelligence")}
}

// Each reservation is committed before dispatch. The OS releases the lock
// after process termination. No lock is held over an HTTP request.
func (s store) access(ctx context.Context, update func(*state)) (state, error) {
	var data state
	if s.directory == "" {
		return data, errors.New("state unavailable")
	}
	if err := os.MkdirAll(s.directory, 0700); err != nil {
		return data, err
	}
	f, err := os.OpenFile(filepath.Join(s.directory, "quota.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return data, err
	}
	defer f.Close()
	for {
		if err := ctx.Err(); err != nil {
			return data, err
		}
		acquired, err := tryLock(f)
		if err != nil {
			return data, err
		}
		if acquired {
			break
		}
		select {
		case <-ctx.Done():
			return data, ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
	path := filepath.Join(s.directory, "quota.json")
	raw, err := os.ReadFile(path)
	if err == nil {
		if len(raw) > 16384 || json.Unmarshal(raw, &data) != nil || data.Providers == nil {
			return state{}, errors.New("invalid quota state")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return state{}, err
	}
	if data.Providers == nil {
		data.Providers = map[string]health{}
	}
	if update == nil {
		return data, nil
	}
	update(&data)
	if err := ctx.Err(); err != nil {
		return state{}, err
	}
	raw, err = json.Marshal(data)
	if err != nil {
		return state{}, err
	}
	return data, atomicfile.Write(path, raw, nil)
}
