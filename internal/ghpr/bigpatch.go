package ghpr

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
)

// diffTooLarge reports whether GitHub refused a pull request's diff for its size: it
// makes none above 20,000 lines or 300 files.
func diffTooLarge(err error) bool {
	return err != nil && strings.Contains(err.Error(), "HTTP 406")
}

// prFile is one file from GitHub's list of what a pull request changes.
type prFile struct {
	Name     string `json:"filename"`
	Previous string `json:"previous_filename"`
	Status   string `json:"status"`
	Changes  int    `json:"changes"`
	Patch    string `json:"patch"`
}

// prFilesPatch builds the patch of a pull request from GitHub's list of its files,
// which has no limit on the lines and ends at 3,000 files.
func prFilesPatch(ctx context.Context, run Runner, repoDir, owner, repo string, number int) ([]byte, error) {
	raw, err := run(ctx, repoDir, "gh", "api", "--paginate",
		fmt.Sprintf("repos/%s/%s/pulls/%d/files?per_page=100", owner, repo, number),
		// One object on each line. The word before each page keeps the output from
		// being JSON: the runner takes JSON for a success even when gh failed, and
		// then a list that ended early would pass for the whole change.
		"--jq", `"page", (.[] | {filename, previous_filename, status, changes, patch})`)
	if err != nil {
		return nil, err
	}
	var out strings.Builder
	for line := range bytes.Lines(raw) {
		if line = bytes.TrimSpace(line); len(line) == 0 || string(line) == "page" {
			continue
		}
		var f prFile
		if err := json.Unmarshal(line, &f, jsontext.AllowInvalidUTF8(true)); err != nil {
			return nil, fmt.Errorf("read the changed files: %w", err)
		}
		f.write(&out)
	}
	if out.Len() == 0 {
		return nil, errors.New("GitHub lists no changed files")
	}
	return []byte(out.String()), nil
}

// write adds the file as git writes it. The modes are not in the list, and nothing
// here reads them.
func (f prFile) write(out *strings.Builder) {
	old := cmp.Or(f.Previous, f.Name)
	from, to := "a/"+old, "b/"+f.Name
	fmt.Fprintf(out, "diff --git %s %s\n", from, to)
	switch f.Status {
	case "added":
		out.WriteString("new file mode 100644\n")
		from = "/dev/null"
	case "removed":
		out.WriteString("deleted file mode 100644\n")
		to = "/dev/null"
	case "renamed":
		fmt.Fprintf(out, "rename from %s\nrename to %s\n", old, f.Name)
	}
	switch {
	case f.Patch != "":
		fmt.Fprintf(out, "--- %s\n+++ %s\n%s\n", from, to, strings.TrimRight(f.Patch, "\n"))
	case f.Changes > 0:
		// Said as a line of the file, so that people and models both see it.
		fmt.Fprintf(out, "--- %s\n+++ %s\n@@ -0,0 +0,0 @@\n [GitHub does not show the %d changed lines of this file]\n", from, to, f.Changes)
	case f.Status != "renamed":
		fmt.Fprintf(out, "Binary files %s and %s differ\n", from, to)
	}
}
