package sessionstore

import (
	"fmt"
	"time"
)

// SecretFind is a place where a secret of the project is in a commit. It never has the
// value.
type SecretFind struct {
	Name string `json:"name"`
	Repo string `json:"repo,omitempty"`
	// File is empty when it is in the message of the commit.
	File   string    `json:"file,omitempty"`
	Commit string    `json:"commit"`
	At     time.Time `json:"at"`
}

// Same reports whether both are the same place.
func (f SecretFind) Same(o SecretFind) bool {
	return f.Name == o.Name && f.Repo == o.Repo && f.File == o.File && f.Commit == o.Commit
}

// Where says it in words.
func (f SecretFind) Where() string {
	if f.File == "" {
		return fmt.Sprintf("%s in the message of %.7s", f.Name, f.Commit)
	}
	return fmt.Sprintf("%s in %s (%.7s)", f.Name, f.File, f.Commit)
}
