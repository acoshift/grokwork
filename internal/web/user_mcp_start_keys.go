package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/atomicfile"
	"github.com/acoshift/grokwork/internal/usermcp"
)

const (
	startKeyTTL    = 24 * time.Hour
	startKeyMaxLen = 200
)

var (
	errStartKeyReused  = errors.New("this idempotencyKey was already used for a different call: use a new key for new work")
	errStartKeyUnknown = errors.New("the first call with this idempotencyKey was cut off, so it is not known whether it went through: look for what it would have made (sessions_list, or the issue or pull request), and if it is not there, call again with a new key")
)

// startKeys remembers the results of calls that carried an idempotencyKey. It is
// on disk because a restart is a common reason for a lost reply. A record is
// written before the call runs, so a call that was cut off is known as such.
type startKeys struct {
	path string

	mu   sync.Mutex
	recs map[string]*startKeyRec
}

type startKeyRec struct {
	Call   string          `json:"call"` // digest of the tool and its arguments
	At     time.Time       `json:"at"`
	Result json.RawMessage `json:"result,omitempty"` // empty until the call succeeded

	running chan struct{} // closed when the call ends; nil after a restart
}

func newStartKeys(dataDir string) *startKeys {
	k := &startKeys{path: filepath.Join(dataDir, "mcp-start-keys.json"), recs: map[string]*startKeyRec{}}
	raw, err := os.ReadFile(k.path)
	if err == nil {
		err = json.Unmarshal(raw, &k.recs)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		// Losing the keys only makes a retry start work again, so boot anyway.
		log.Printf("warn: read idempotency keys: %v", err)
	}
	maps.DeleteFunc(k.recs, func(_ string, r *startKeyRec) bool { return r == nil })
	if k.recs == nil {
		k.recs = map[string]*startKeyRec{}
	}
	return k
}

// saveLocked drops expired records and writes the rest.
func (k *startKeys) saveLocked() error {
	maps.DeleteFunc(k.recs, func(_ string, r *startKeyRec) bool {
		return r.running == nil && time.Since(r.At) > startKeyTTL
	})
	raw, err := json.Marshal(k.recs)
	if err != nil {
		return err
	}
	return atomicfile.Write(k.path, raw, 0o600)
}

// once runs call, unless an earlier one with the same id succeeded: then it
// returns that result. While the earlier one still runs, it waits for it.
func (k *startKeys) once(ctx context.Context, id, digest string, call func() (any, error)) (any, error) {
	for {
		k.mu.Lock()
		rec := k.recs[id]
		if rec == nil || rec.running == nil && time.Since(rec.At) > startKeyTTL {
			break
		}
		running, result := rec.running, rec.Result
		k.mu.Unlock()
		switch {
		case rec.Call != digest:
			return nil, errStartKeyReused
		case running != nil:
			select {
			case <-running:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		case len(result) == 0:
			return nil, errStartKeyUnknown
		default:
			var out map[string]any
			if err := json.Unmarshal(result, &out); err != nil {
				return nil, errStartKeyUnknown
			}
			out["replayed"] = true
			return out, nil
		}
	}
	rec := &startKeyRec{Call: digest, At: time.Now(), running: make(chan struct{})}
	k.recs[id] = rec
	err := k.saveLocked()
	if err != nil {
		delete(k.recs, id)
	}
	k.mu.Unlock()
	if err != nil {
		log.Printf("error: save idempotency key: %v", err)
		return nil, errors.New("could not record the idempotencyKey, so nothing was started")
	}

	finished := false
	var out any
	defer func() {
		k.mu.Lock()
		defer k.mu.Unlock()
		close(rec.running)
		rec.running = nil
		switch {
		case !finished: // a panic: whether it went through is not known
			return
		case err != nil:
			delete(k.recs, id)
		default:
			raw, mErr := json.Marshal(out)
			if mErr != nil {
				log.Printf("error: record idempotent result: %v", mErr)
				return
			}
			rec.Result = raw
		}
		if sErr := k.saveLocked(); sErr != nil {
			log.Printf("error: save idempotency key: %v", sErr)
		}
	}()
	out, err = call()
	finished = true
	return out, err
}

// callUserMCPToolOnce is callUserMCPTool for callers that may repeat a call they
// got no answer to.
func (s *Server) callUserMCPToolOnce(ctx context.Context, p userMCPPrincipal, name string, args map[string]any) (any, error) {
	v, given := args[usermcp.ArgIdempotencyKey]
	// A tool the caller may not use now is refused below, also when it ran before.
	if !given || !usermcp.TakesIdempotencyKey(name) || !usermcp.ToolAllowed(name, s.userMCPGates(p)) {
		return s.callUserMCPTool(ctx, p, name, args)
	}
	key, ok := v.(string)
	key = strings.TrimSpace(key)
	if !ok || len(key) > startKeyMaxLen {
		return nil, fmt.Errorf("idempotencyKey must be a string of at most %d characters", startKeyMaxLen)
	}
	if key == "" { // models fill in optional arguments with an empty string
		return s.callUserMCPTool(ctx, p, name, args)
	}
	rest := maps.Clone(args)
	delete(rest, usermcp.ArgIdempotencyKey)
	raw, err := json.Marshal(rest) // sorts the keys
	if err != nil {
		return nil, err
	}
	return s.mcpStarts.once(ctx, startKeyDigest(p.auditSource(), p.ActorID, key), startKeyDigest(name, string(raw)), func() (any, error) {
		return s.callUserMCPTool(ctx, p, name, rest)
	})
}

// startKeyDigest keeps prompts and ids out of the file.
func startKeyDigest(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		fmt.Fprintf(h, "%d:%s", len(part), part)
	}
	return hex.EncodeToString(h.Sum(nil))
}
