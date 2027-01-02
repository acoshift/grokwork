package webpush

import (
	"cmp"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/atomicfile"
)

const (
	FileName = "web-push.json"
	// MaxDevices is how many devices one person can have.
	MaxDevices = 10
	// maxUnseen ends a device on which nobody has opened the app for this long.
	maxUnseen = 60 * 24 * time.Hour
	// seenEvery is how often opening the app is written down.
	seenEvery = time.Hour
)

var (
	ErrTooMany = fmt.Errorf("you already have %d devices. Remove one first", MaxDevices)
	ErrUnknown = errors.New("this device is not turned on")
	// ErrSave is a failed write. Nothing changed then.
	ErrSave = errors.New("webpush: could not save")
)

// Device is one browser that a person turned notices on for. Endpoint, P256dh, and
// Auth are credentials: never show, log, or audit them.
type Device struct {
	ID       string `json:"id"`
	ActorID  string `json:"actorId"`
	Name     string `json:"name"`
	Service  string `json:"service"`
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
	// Session is a hash of the web session that the device last used (SessionRef),
	// so that signing out there ends the notices there.
	Session string    `json:"session"`
	Created time.Time `json:"created"`
	Seen    time.Time `json:"seen"`
}

// fileShape keeps the key and the devices in one file on purpose. Devices work only
// with the key they subscribed with, so neither may be lost without the other.
type fileShape struct {
	// Key is the private key (PKCS #8).
	Key     []byte   `json:"key"`
	Devices []Device `json:"devices"`
}

// Store holds the server's key and everybody's devices.
type Store struct {
	path string
	now  func() time.Time

	mu      sync.Mutex
	key     *ecdsa.PrivateKey // nil until the first use
	devices map[string]Device // by id
}

// Open reads the file. A file that is there but cannot be read is an error: a new
// key would end every device's notices without a word.
func Open(dataDir string) (*Store, error) {
	s := &Store{path: filepath.Join(dataDir, FileName), now: time.Now, devices: map[string]Device{}}
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("webpush: read %s: %w", FileName, errors.Unwrap(err))
	}
	// The details of these errors could quote the file.
	var f fileShape
	if json.Unmarshal(raw, &f) != nil {
		return nil, fmt.Errorf("webpush: %s is damaged", FileName)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(f.Key)
	key, ok := parsed.(*ecdsa.PrivateKey)
	if err != nil || !ok || key.Curve != elliptic.P256() {
		return nil, fmt.Errorf("webpush: the key in %s is damaged", FileName)
	}
	s.key = key
	for _, d := range f.Devices {
		if d.ID != "" && d.ActorID != "" && d.Endpoint != "" {
			s.devices[d.ID] = d
		}
	}
	return s, nil
}

// SessionRef names a web session without being one: the id itself signs in.
func SessionRef(sessionID string) string {
	sum := sha256.Sum256([]byte("web-push " + sessionID))
	return hex.EncodeToString(sum[:16])
}

// write stores key and devices, and makes them current only when that worked.
func (s *Store) write(key *ecdsa.PrivateKey, devices map[string]Device) error {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return errors.New("webpush: could not encode the key")
	}
	list := slices.SortedFunc(maps.Values(devices), func(a, b Device) int { return cmp.Compare(a.ID, b.ID) })
	raw, err := json.Marshal(fileShape{Key: der, Devices: list})
	if err != nil {
		return errors.New("webpush: could not encode the devices")
	}
	if err := atomicfile.Write(s.path, append(raw, '\n'), 0o600); err != nil {
		return fmt.Errorf("%w: %w", ErrSave, err)
	}
	s.key, s.devices = key, devices
	return nil
}

// Key returns the server's key, and makes it the first time.
func (s *Store) Key() (*ecdsa.PrivateKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keyLocked()
}

func (s *Store) keyLocked() (*ecdsa.PrivateKey, error) {
	if s.key != nil {
		return s.key, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	if err := s.write(key, s.devices); err != nil {
		return nil, err
	}
	return key, nil
}

// change edits a copy of the devices and stores it. fn reports whether it changed
// anything; without a change nothing is written.
func (s *Store) change(fn func(map[string]Device) (bool, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := maps.Clone(s.devices)
	changed, err := fn(next)
	if err != nil || !changed {
		return err
	}
	key, err := s.keyLocked()
	if err != nil {
		return err
	}
	return s.write(key, next)
}

// Add turns a device on for d.ActorID and returns it with its id. added is false
// when that person had it already. An endpoint belongs to one person, the last who
// turned it on. replaces is the endpoint that the browser gave up for this one, and
// must belong to the same person; the device then keeps its id.
func (s *Store) Add(d Device, replaces string) (_ Device, added bool, err error) {
	if d.ActorID == "" || d.Session == "" {
		return Device{}, false, errors.New("sign in first")
	}
	if d.Service, err = CheckEndpoint(d.Endpoint); err != nil {
		return Device{}, false, err
	}
	if _, _, err := checkKeys(d.P256dh, d.Auth); err != nil {
		return Device{}, false, err
	}
	err = s.change(func(all map[string]Device) (bool, error) {
		now := s.now().UTC()
		d.ID, d.Created, d.Seen = "", now, now
		for id, old := range all {
			same := old.Endpoint == d.Endpoint
			if old.ActorID == d.ActorID && (same || replaces != "" && old.Endpoint == replaces) {
				d.ID, d.Created = id, old.Created
				delete(all, id)
			} else if same {
				delete(all, id)
			}
		}
		if d.ID == "" && replaces != "" {
			return false, ErrUnknown
		}
		if d.ID == "" {
			added = true
			n := 0
			for _, old := range all {
				if old.ActorID == d.ActorID && !s.stale(old) {
					n++
				}
			}
			if n >= MaxDevices {
				return false, ErrTooMany
			}
			d.ID = newID()
		}
		all[d.ID] = d
		maps.DeleteFunc(all, func(_ string, old Device) bool { return s.stale(old) })
		return true, nil
	})
	if err != nil {
		return Device{}, false, err
	}
	return d, added, nil
}

func newID() string {
	raw := make([]byte, 8)
	rand.Read(raw)
	return hex.EncodeToString(raw)
}

func (s *Store) stale(d Device) bool { return s.now().Sub(d.Seen) > maxUnseen }

// Seen notes that actorID opened the app on the device with this endpoint, in the
// given session, and returns the device's id: empty when it is off. When another
// person had it on, they are no longer the one who uses it, so theirs ends.
func (s *Store) Seen(actorID, endpoint, session string) (id string, err error) {
	err = s.change(func(all map[string]Device) (bool, error) {
		for key, d := range all {
			if d.Endpoint != endpoint {
				continue
			}
			if d.ActorID != actorID || s.stale(d) {
				delete(all, key)
				return true, nil
			}
			id = key
			now := s.now().UTC()
			if d.Session == session && now.Sub(d.Seen) < seenEvery {
				return false, nil
			}
			d.Session, d.Seen = session, now
			all[key] = d
			return true, nil
		}
		return false, nil
	})
	return id, err
}

// List returns a person's devices, the first one first.
func (s *Store) List(actorID string) []Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Device
	for _, d := range s.devices {
		if d.ActorID == actorID && !s.stale(d) {
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(a, b Device) int {
		return cmp.Or(a.Created.Compare(b.Created), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// Current returns the device as it is now, if it still belongs to actorID.
func (s *Store) Current(actorID, id string) (Device, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.devices[id]
	return d, ok && d.ActorID == actorID && !s.stale(d)
}

// Remove turns one of a person's devices off.
func (s *Store) Remove(actorID, id string) error {
	n, err := s.removeWhere(func(d Device) bool { return d.ID == id && d.ActorID == actorID })
	if err == nil && n == 0 {
		return ErrUnknown
	}
	return err
}

// RemoveEndpoint drops a subscription that its push service said has ended.
func (s *Store) RemoveEndpoint(endpoint string) error {
	_, err := s.removeWhere(func(d Device) bool { return d.Endpoint == endpoint })
	return err
}

// RemoveSession turns off what was last used in a web session that was signed out.
func (s *Store) RemoveSession(session string) error {
	_, err := s.removeWhere(func(d Device) bool { return d.Session == session })
	return err
}

// RemoveActor turns off all of a person's devices.
func (s *Store) RemoveActor(actorID string) (int, error) {
	return s.removeWhere(func(d Device) bool { return d.ActorID == actorID })
}

func (s *Store) removeWhere(gone func(Device) bool) (n int, err error) {
	err = s.change(func(all map[string]Device) (bool, error) {
		maps.DeleteFunc(all, func(_ string, d Device) bool {
			if !gone(d) {
				return false
			}
			n++
			return true
		})
		return n > 0, nil
	})
	return n, err
}

// RewriteActor gives the devices of a linked login to its account. Past the limit,
// the ones that were opened longest ago go.
func (s *Store) RewriteActor(same func(actorID string) bool, to string) error {
	to = strings.TrimSpace(to)
	if to == "" {
		return errors.New("webpush: empty account")
	}
	return s.change(func(all map[string]Device) (bool, error) {
		changed := false
		var mine []Device
		for id, d := range all {
			if d.ActorID != to && same(d.ActorID) {
				d.ActorID = to
				all[id] = d
				changed = true
			}
			if d.ActorID == to {
				mine = append(mine, d)
			}
		}
		if changed && len(mine) > MaxDevices {
			slices.SortFunc(mine, func(a, b Device) int { return b.Seen.Compare(a.Seen) })
			for _, d := range mine[MaxDevices:] {
				delete(all, d.ID)
			}
		}
		return changed, nil
	})
}
