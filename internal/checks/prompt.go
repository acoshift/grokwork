package checks

import (
	"fmt"
	"strings"
)

// FilePrompt asks an agent to write the checks file of a repository. repo names it when
// the project has several, and commands are the ones people set up for the project
// before.
func FilePrompt(repo string, commands []string) string {
	var b strings.Builder
	b.WriteString("Write `" + Path + "`")
	if repo != "" {
		fmt.Fprintf(&b, " in the repository %q", repo)
	}
	b.WriteString(`. It names the checks that Grok Work runs on its own server for each commit of a pull request. If the file is there already, repair or improve it.

Find out what is checked today, and port it faithfully: the jobs of .github/workflows that run for pull requests are the best source. Leave out jobs that build images, deploy, or need a secret or a service such as a database, and list those in your last message. Do not change or remove any workflow.

` + "```yaml" + `
version: 1
checks:
  api:                          # lowercase letters, digits, - and _
    dir: api                    # where it runs; leave out for the top of the repository
    paths: [api/**, proto/**]   # run only when one of these changed; leave out to always run
    timeout: 10m                # 20m when left out, 1h at most
    run: |                      # a shell script, stops at the first command that fails
      go vet ./...
      go build ./...
` + "```" + `

- An unknown key is an error, and there are at most 20 checks.
- The server is a Mac. Every check gets a fresh checkout of its own, and all run at the same time. So each one installs what it needs, and none can use what another one made. Put steps that share an install into one check.
- Write only inside the checkout or to $TMPDIR, never to a fixed place such as /tmp/app. Leave out steps that free disk space: everything is deleted at the end.
- No token is there. Available are CI=true, GW_SHA, GW_BRANCH, GW_BASE, GW_PR (0 for a session), and GW_CPUS.
- paths must name every folder that a check depends on, such as shared packages and lock files. When you are not sure, leave paths out: a check too many is better than one too few.
- When a workflow pins the version of a tool, see whether the repository pins it too (go.mod, .tool-versions, package.json). If not, say so in your last message.

Run every command yourself before you finish, and say how long each took.
`)
	if len(commands) > 0 {
		b.WriteString("\nThese commands were set up for this project before. They may cover several repositories, and be old:\n")
		for _, c := range commands {
			b.WriteString("- " + c + "\n")
		}
	}
	return b.String()
}
