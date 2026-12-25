package bot

import (
	"net"
	"sync"
	"testing"

	"github.com/acoshift/grokwork/internal/agentmcp"
)

// Runs that start together share one bridge, and each may launch its CLI only
// once the socket answers.
func TestStartAgentBridgeAtOnce(t *testing.T) {
	for range 20 {
		b, _ := testFixBot(t)
		if err := b.ensureAgentPlaneForTest(); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				b.startAgentBridge()
				c, err := net.Dial("unix", agentmcp.ShortUnixPath(b.AgentSockPath()))
				if err != nil {
					t.Errorf("no bridge after start: %v", err)
					return
				}
				_ = c.Close()
			})
		}
		wg.Wait()
		b.ShutdownAgentPlane(t.Context())
	}
}

func TestShutdownAgentPlaneDuringStart(t *testing.T) {
	b, _ := testFixBot(t)
	if err := b.ensureAgentPlaneForTest(); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(b.startAgentBridge)
	wg.Go(func() { b.ShutdownAgentPlane(t.Context()) })
	wg.Wait()
	b.ShutdownAgentPlane(t.Context())
}
