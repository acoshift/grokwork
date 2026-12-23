// Package iosdevice persists APNs device tokens and one focused Live Activity
// per actor per device. The file is a system of record: a truncated write
// would drop every registered phone, so persistence goes through atomicfile.
package iosdevice

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/acoshift/grokwork/internal/atomicfile"
)

const FileName = "ios-devices.json"

// Device is one phone registration. Tokens are stored, never echoed by list APIs.
type Device struct {
	ActorID           string    `json:"actorId"`
	DeviceID          string    `json:"deviceId"`
	TokenID           string    `json:"tokenId,omitempty"` // gl_ public id that registered it
	APNsToken         string    `json:"apnsToken"`
	LiveActivityToken string    `json:"liveActivityToken,omitempty"`
	FocusSessionID    string    `json:"focusSessionId,omitempty"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

type fileShape struct {
	Devices []Device `json:"devices"`
}

// Store is the crash-safe device registry.
type Store struct {
	mu   sync.Mutex
	path string
	by   map[string]Device // actorID + "\x00" + deviceID
}

func New(dataDir string) (*Store, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, fmt.Errorf("iosdevice: empty data dir")
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{
		path: filepath.Join(dataDir, FileName),
		by:   map[string]Device{},
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func key(actorID, deviceID string) string {
	return actorID + "\x00" + deviceID
}

func (s *Store) load() error {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	var f fileShape
	if err := json.Unmarshal(raw, &f); err != nil {
		return fmt.Errorf("iosdevice: parse %s: %w", FileName, err)
	}
	for _, d := range f.Devices {
		d.ActorID = strings.TrimSpace(d.ActorID)
		d.DeviceID = strings.TrimSpace(d.DeviceID)
		if d.ActorID == "" || d.DeviceID == "" {
			continue
		}
		s.by[key(d.ActorID, d.DeviceID)] = d
	}
	return nil
}

func (s *Store) saveLocked() error {
	out := fileShape{Devices: make([]Device, 0, len(s.by))}
	for _, d := range s.by {
		out.Devices = append(out.Devices, d)
	}
	raw, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(s.path, append(raw, '\n'), 0o600)
}

// ValidDeviceID reports whether id is a safe path-free identifier.
func ValidDeviceID(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" || len(id) > 128 {
		return false
	}
	for _, r := range id {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.' {
			continue
		}
		return false
	}
	return true
}

// ValidAPNsToken reports whether tok looks like a hex APNs device token.
func ValidAPNsToken(tok string) bool {
	tok = strings.TrimSpace(tok)
	if len(tok) < 32 || len(tok) > 200 {
		return false
	}
	for _, r := range tok {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
			continue
		}
		return false
	}
	return true
}

// Upsert registers or refreshes a device. Empty APNs token is refused.
func (s *Store) Upsert(d Device) error {
	if s == nil {
		return fmt.Errorf("iosdevice: nil store")
	}
	d.ActorID = strings.TrimSpace(d.ActorID)
	d.DeviceID = strings.TrimSpace(d.DeviceID)
	d.APNsToken = strings.TrimSpace(d.APNsToken)
	d.TokenID = strings.TrimSpace(d.TokenID)
	if d.ActorID == "" || !ValidDeviceID(d.DeviceID) {
		return fmt.Errorf("iosdevice: invalid device")
	}
	if !ValidAPNsToken(d.APNsToken) {
		return fmt.Errorf("iosdevice: invalid apns token")
	}
	d.UpdatedAt = time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	if prev, ok := s.by[key(d.ActorID, d.DeviceID)]; ok {
		if d.LiveActivityToken == "" {
			d.LiveActivityToken = prev.LiveActivityToken
		}
		if d.FocusSessionID == "" {
			d.FocusSessionID = prev.FocusSessionID
		}
	}
	s.by[key(d.ActorID, d.DeviceID)] = d
	return s.saveLocked()
}

// Get returns one device.
func (s *Store) Get(actorID, deviceID string) (Device, bool) {
	if s == nil {
		return Device{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.by[key(strings.TrimSpace(actorID), strings.TrimSpace(deviceID))]
	return d, ok
}

// ListActor returns every device for actorID. Tokens stay on the struct;
// HTTP list handlers must omit them.
func (s *Store) ListActor(actorID string) []Device {
	if s == nil {
		return nil
	}
	actorID = strings.TrimSpace(actorID)
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Device
	for _, d := range s.by {
		if d.ActorID == actorID {
			out = append(out, d)
		}
	}
	return out
}

// Focused returns devices that currently have a Live Activity session.
func (s *Store) Focused() []Device {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Device
	for _, d := range s.by {
		if strings.TrimSpace(d.FocusSessionID) != "" && strings.TrimSpace(d.LiveActivityToken) != "" {
			out = append(out, d)
		}
	}
	return out
}

// SetFocus records the Live Activity push token and focused session.
// Empty sessionID clears focus but keeps the activity token until Unfocus
// or Delete.
func (s *Store) SetFocus(actorID, deviceID, activityToken, sessionID string) error {
	if s == nil {
		return fmt.Errorf("iosdevice: nil store")
	}
	actorID = strings.TrimSpace(actorID)
	deviceID = strings.TrimSpace(deviceID)
	activityToken = strings.TrimSpace(activityToken)
	sessionID = strings.TrimSpace(sessionID)
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.by[key(actorID, deviceID)]
	if !ok {
		return fmt.Errorf("iosdevice: device not registered")
	}
	if activityToken != "" {
		if !ValidAPNsToken(activityToken) {
			return fmt.Errorf("iosdevice: invalid live activity token")
		}
		d.LiveActivityToken = activityToken
	}
	d.FocusSessionID = sessionID
	d.UpdatedAt = time.Now().UTC()
	s.by[key(actorID, deviceID)] = d
	return s.saveLocked()
}

// ClearFocus drops the focused session for one device.
func (s *Store) ClearFocus(actorID, deviceID string) error {
	return s.SetFocus(actorID, deviceID, "", "")
}

// Delete removes one device.
func (s *Store) Delete(actorID, deviceID string) error {
	if s == nil {
		return fmt.Errorf("iosdevice: nil store")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := key(strings.TrimSpace(actorID), strings.TrimSpace(deviceID))
	if _, ok := s.by[k]; !ok {
		return nil
	}
	delete(s.by, k)
	return s.saveLocked()
}

// DeleteActor removes every device for actorID (logout of every phone).
func (s *Store) DeleteActor(actorID string) error {
	if s == nil {
		return nil
	}
	actorID = strings.TrimSpace(actorID)
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for k, d := range s.by {
		if d.ActorID == actorID {
			delete(s.by, k)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return s.saveLocked()
}

// DeleteByTokenID removes devices registered with a revoked gl_ public id.
func (s *Store) DeleteByTokenID(tokenID string) error {
	if s == nil {
		return nil
	}
	tokenID = strings.TrimSpace(tokenID)
	if tokenID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for k, d := range s.by {
		if d.TokenID == tokenID {
			delete(s.by, k)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return s.saveLocked()
}

// DeleteAPNsToken drops every registration of a token Apple reported as gone.
func (s *Store) DeleteAPNsToken(tok string) error {
	if s == nil {
		return nil
	}
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for k, d := range s.by {
		if strings.EqualFold(d.APNsToken, tok) || strings.EqualFold(d.LiveActivityToken, tok) {
			delete(s.by, k)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return s.saveLocked()
}
