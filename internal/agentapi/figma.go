package agentapi

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/acoshift/grokwork/internal/figma"
)

// FigmaImage is a rendered node. Stdio emits it as text plus an image block
// so the PNG is not stuffed into a JSON string the model has to unpack.
type FigmaImage struct {
	Caption string `json:"caption"`
	PNG     []byte `json:"-"`
	TooBig  bool   `json:"tooBig,omitempty"`
}

// ContentBlocks is the MCP content array for this render.
func (img FigmaImage) ContentBlocks() []map[string]any {
	blocks := []map[string]any{{"type": "text", "text": img.Caption}}
	if len(img.PNG) > 0 {
		blocks = append(blocks, map[string]any{
			"type":     "image",
			"data":     base64.StdEncoding.EncodeToString(img.PNG),
			"mimeType": "image/png",
		})
	}
	return blocks
}

func (s *Service) figmaClient(project string, fresh bool) (*figma.Client, error) {
	if s.FigmaEnabled != nil && !s.FigmaEnabled(project) {
		return nil, fmt.Errorf("figma is not enabled for this project")
	}
	key := ""
	if s.FigmaAPIKey != nil {
		key = s.FigmaAPIKey(project)
	}
	if strings.TrimSpace(key) == "" {
		return nil, fmt.Errorf("figma: no API token")
	}
	newClient := s.FigmaNew
	if newClient == nil {
		newClient = figma.New
	}
	c := newClient(key)
	c.Fresh = fresh
	return c, nil
}

// GetFigma returns a trimmed outline for a file URL or file key on the
// token's project, from the cache unless fresh. It has no project argument: the minted session picks the account.
func (s *Service) GetFigma(ctx context.Context, token, ref, node string, fresh bool) (figma.Outline, error) {
	cred, err := s.verify(token)
	if err != nil {
		return figma.Outline{}, err
	}
	if !cred.Caps.FigmaRead {
		return figma.Outline{}, fmt.Errorf("forbidden: figma read")
	}
	fileKey, nodeID, err := figma.ParseRef(ref, node)
	if err != nil {
		return figma.Outline{}, err
	}
	client, err := s.figmaClient(cred.Project, fresh)
	if err != nil {
		return figma.Outline{}, err
	}
	return client.Outline(ctx, fileKey, nodeID)
}

// FigmaImage renders one node with the token's project account.
func (s *Service) FigmaImage(ctx context.Context, token, ref, node string, fresh bool) (FigmaImage, error) {
	cred, err := s.verify(token)
	if err != nil {
		return FigmaImage{}, err
	}
	if !cred.Caps.FigmaRead {
		return FigmaImage{}, fmt.Errorf("forbidden: figma read")
	}
	fileKey, nodeID, err := figma.ParseRef(ref, node)
	if err != nil {
		return FigmaImage{}, err
	}
	client, err := s.figmaClient(cred.Project, fresh)
	if err != nil {
		return FigmaImage{}, err
	}
	img, err := client.RenderPNG(ctx, fileKey, nodeID)
	if errors.Is(err, figma.ErrRenderTooLarge) {
		return FigmaImage{Caption: "render is too large; narrow the node", TooBig: true}, nil
	}
	if err != nil {
		return FigmaImage{}, err
	}
	caption := fmt.Sprintf("Figma render of node %s in file %s, %dx%d px", nodeID, fileKey, img.Width, img.Height)
	if img.AgeSeconds > 0 {
		caption += fmt.Sprintf(", read %ds ago", img.AgeSeconds)
	}
	return FigmaImage{Caption: caption, PNG: img.PNG}, nil
}
