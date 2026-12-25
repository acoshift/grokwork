package web

import (
	"testing"
)

func TestValidCloneProjectNameAllowsUnicode(t *testing.T) {
	if err := validCloneProjectName("โปรเจกต์"); err != nil {
		t.Fatal(err)
	}
	if err := validCloneProjectName("my app"); err == nil {
		t.Fatal("space accepted")
	}
}
