package adobe

import (
	"os"
	"testing"

	"github.com/cyi-cc/vivid2api/backend/internal/adobewaa"
	"github.com/cyi-cc/vivid2api/backend/internal/waa/goja/parser"
)

func TestParseFPJS(t *testing.T) {
	b, err := os.ReadFile(`F:\_fpjs_agent.js`)
	if err != nil {
		t.Skip("no fpjs file")
	}
	out := adobewaa.StripESMForTest(string(b))
	t.Logf("len %d -> %d", len(b), len(out))
	if werr := os.WriteFile(`F:\_fpjs_stripped.js`, []byte(out), 0o644); werr != nil {
		t.Log(werr)
	}
	_, err = parser.ParseFile(nil, "fpjs.js", out, 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	t.Log("parse ok")
}
