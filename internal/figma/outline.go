package figma

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	json "encoding/json/v2"
)

const (
	maxOutlineDepth    = 4
	maxOutlineChildren = 40
	maxTextRunes       = 400
	maxOutlineRunes    = 12000
)

// Outline is the trimmed tree returned to an agent.
type Outline struct {
	FileKey      string `json:"fileKey"`
	FileName     string `json:"fileName,omitempty"`
	EditorType   string `json:"editorType,omitempty"`
	LastModified string `json:"lastModified,omitempty"`
	NodeID       string `json:"nodeId,omitempty"`
	Node         *Node  `json:"node,omitempty"`
	Truncated    bool   `json:"truncated,omitempty"`
	// AgeSeconds is set when the answer came from the cache.
	AgeSeconds int `json:"ageSeconds,omitzero"`
}

// Bounds is a node's absolute box in the file.
type Bounds struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Node is one trimmed Figma node.
type Node struct {
	ID              string  `json:"id,omitempty"`
	Name            string  `json:"name,omitempty"`
	Type            string  `json:"type,omitempty"`
	Bounds          *Bounds `json:"bounds,omitempty"`
	Text            string  `json:"text,omitempty"`
	Fill            string  `json:"fill,omitempty"`
	Component       string  `json:"component,omitempty"`
	Children        []Node  `json:"children,omitempty"`
	OmittedChildren int     `json:"omittedChildren,omitempty"`
}

type rawFile struct {
	Name         string                   `json:"name"`
	EditorType   string                   `json:"editorType"`
	LastModified string                   `json:"lastModified"`
	Document     *rawNode                 `json:"document"`
	Components   map[string]rawComp       `json:"components"`
	Nodes        map[string]*rawNodeEntry `json:"nodes"`
}

type rawNodeEntry struct {
	Document   *rawNode           `json:"document"`
	Components map[string]rawComp `json:"components"`
}

type rawComp struct {
	Name string `json:"name"`
}

type rawNode struct {
	ID                  string    `json:"id"`
	Name                string    `json:"name"`
	Type                string    `json:"type"`
	Characters          string    `json:"characters"`
	ComponentID         string    `json:"componentId"`
	AbsoluteBoundingBox *rawBox   `json:"absoluteBoundingBox"`
	Fills               []rawFill `json:"fills"`
	Children            []rawNode `json:"children"`
}

type rawBox struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type rawFill struct {
	Type    string    `json:"type"`
	Visible *bool     `json:"visible"`
	Color   *rawColor `json:"color"`
}

type rawColor struct {
	R float64 `json:"r"`
	G float64 `json:"g"`
	B float64 `json:"b"`
	A float64 `json:"a"`
}

func decodeOutline(raw []byte, fileKey, nodeID string) (Outline, error) {
	var file rawFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return Outline{}, fmt.Errorf("figma: decode file: %w", err)
	}
	if err := unsupportedEditor(file.EditorType); err != nil {
		return Outline{}, err
	}
	comps := file.Components
	doc := file.Document
	if nodeID != "" {
		entry := file.Nodes[nodeID]
		if entry == nil && len(file.Nodes) == 1 {
			for _, e := range file.Nodes {
				entry = e
			}
		}
		if entry == nil || entry.Document == nil {
			return Outline{}, fmt.Errorf("figma: node %s not found", nodeID)
		}
		doc = entry.Document
		if len(entry.Components) > 0 {
			comps = entry.Components
		}
	}
	if doc == nil {
		return Outline{}, fmt.Errorf("figma: empty document")
	}
	names := make(map[string]string, len(comps))
	for id, comp := range comps {
		if comp.Name != "" {
			names[id] = comp.Name
		}
	}
	st := &walkState{budget: maxOutlineRunes, components: names}
	node := st.walk(doc, 0)
	return Outline{
		FileKey:      fileKey,
		FileName:     st.take(file.Name, 200),
		EditorType:   file.EditorType,
		LastModified: file.LastModified,
		NodeID:       nodeID,
		Node:         &node,
		Truncated:    st.truncated,
	}, nil
}

func unsupportedEditor(editorType string) error {
	switch strings.ToLower(strings.TrimSpace(editorType)) {
	case "", "figma", "design":
		return nil
	case "figjam":
		return fmt.Errorf("figma: FigJam files are not supported")
	case "slides":
		return fmt.Errorf("figma: Slides files are not supported")
	default:
		return fmt.Errorf("figma: unsupported editor type %q", editorType)
	}
}

type walkState struct {
	budget     int
	truncated  bool
	components map[string]string
}

func (st *walkState) walk(n *rawNode, depth int) Node {
	if n == nil {
		return Node{}
	}
	out := Node{
		ID:   n.ID,
		Name: st.take(n.Name, 200),
		Type: n.Type,
	}
	if n.AbsoluteBoundingBox != nil {
		b := n.AbsoluteBoundingBox
		out.Bounds = &Bounds{X: b.X, Y: b.Y, Width: b.Width, Height: b.Height}
	}
	if text := strings.TrimSpace(n.Characters); text != "" {
		out.Text = st.take(text, maxTextRunes)
	}
	if fill := solidFill(n.Fills); fill != "" {
		out.Fill = fill
	}
	if n.ComponentID != "" {
		if name := st.components[n.ComponentID]; name != "" {
			out.Component = st.take(name, 200)
		}
	}
	if len(n.Children) == 0 {
		return out
	}
	if depth >= maxOutlineDepth {
		out.OmittedChildren = len(n.Children)
		st.truncated = true
		return out
	}
	limit := min(len(n.Children), maxOutlineChildren)
	if limit < len(n.Children) {
		out.OmittedChildren = len(n.Children) - limit
		st.truncated = true
	}
	out.Children = make([]Node, 0, limit)
	for _, child := range n.Children[:limit] {
		if st.budget <= 0 {
			out.OmittedChildren += limit - len(out.Children)
			st.truncated = true
			break
		}
		out.Children = append(out.Children, st.walk(&child, depth+1))
	}
	return out
}

func (st *walkState) take(s string, maxRunes int) string {
	if s == "" {
		return ""
	}
	if maxRunes > 0 && utf8.RuneCountInString(s) > maxRunes {
		s = string([]rune(s)[:maxRunes]) + "…"
		st.truncated = true
	}
	n := utf8.RuneCountInString(s)
	if n > st.budget {
		st.truncated = true
		if st.budget <= 0 {
			return ""
		}
		s = string([]rune(s)[:st.budget])
		st.budget = 0
		return s
	}
	st.budget -= n
	return s
}

func solidFill(fills []rawFill) string {
	for _, f := range fills {
		if f.Visible != nil && !*f.Visible {
			continue
		}
		if !strings.EqualFold(f.Type, "SOLID") || f.Color == nil {
			continue
		}
		if f.Color.A == 0 {
			continue
		}
		return hexColor(f.Color.R, f.Color.G, f.Color.B)
	}
	return ""
}

func hexColor(r, g, b float64) string {
	return fmt.Sprintf("#%02X%02X%02X", clampByte(r), clampByte(g), clampByte(b))
}

func clampByte(v float64) int {
	n := int(math.Round(v * 255))
	return min(255, max(0, n))
}
