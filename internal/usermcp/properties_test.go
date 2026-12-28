package usermcp

import "testing"

// A project-agent chat on Gemini gets these tools, and agy drops, without a word,
// each one whose schema has null for its properties.
func TestEveryToolHasAPropertiesObject(t *testing.T) {
	for _, d := range ToolDefs() {
		if props, ok := d.InputSchema["properties"].(map[string]any); !ok || props == nil {
			t.Errorf("%s has no properties object", d.Name)
		}
	}
}
