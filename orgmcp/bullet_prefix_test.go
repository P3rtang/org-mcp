package orgmcp_test

import (
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/orgmcp"
)

// bulletMarkerSubject is the interface under test: the marker a
// newly created or converted bullet renders with, driven by
// ORG_MCP_PLAIN_BULLET_MARKER / ORG_MCP_CHECKBOX_BULLET_MARKER
// (defaults: plain star — deliberately distinct from checkbox
// bullets — checkbox dash; `keep` preserves the bullet's current
// marker on conversion).
type bulletMarkerSubject interface {
	renderBullet(plainEnv, checkboxEnv, action string) string
}

type bulletMarkerRunner struct{}

func (bulletMarkerRunner) renderBullet(plainEnv, checkboxEnv, action string) string {
	header := orgmcp.NewHeader(orgmcp.None, "H")
	var bullet *orgmcp.Bullet
	switch action {
	case "create-checked":
		bullet = orgmcp.NewBullet(&header, orgmcp.Checked)
	case "convert-to-plain":
		bullet = orgmcp.NewBullet(&header, orgmcp.Checked)
		bullet.SetCheckbox(orgmcp.NoCheck)
	case "convert-to-checked":
		bullet = orgmcp.NewBullet(&header, orgmcp.NoCheck)
		bullet.SetCheckbox(orgmcp.Checked)
	default: // create-plain
		bullet = orgmcp.NewBullet(&header, orgmcp.NoCheck)
	}
	bullet.SetContent("item")
	var b strings.Builder
	bullet.Render(&b, -1)
	return strings.TrimSpace(b.String())
}

type bulletMarkerCase struct {
	caseName    string
	plainEnv    string
	checkboxEnv string
	action      string
	want        string
}

func (c bulletMarkerCase) name() string { return c.caseName }

func (c bulletMarkerCase) run(t *testing.T) {
	t.Helper()
	t.Setenv("ORG_MCP_PLAIN_BULLET_MARKER", c.plainEnv)
	t.Setenv("ORG_MCP_CHECKBOX_BULLET_MARKER", c.checkboxEnv)
	subject := bulletMarkerSubject(bulletMarkerRunner{})
	if got := subject.renderBullet(c.plainEnv, c.checkboxEnv, c.action); got != c.want {
		t.Errorf("plain=%q checkbox=%q action %q: rendered %q, want %q", c.plainEnv, c.checkboxEnv, c.action, got, c.want)
	}
}

func TestPlainBulletMarkerConfig(t *testing.T) {
	cases := []bulletMarkerCase{
		{"unset keeps star distinction", "", "", "create-plain", "* item"},
		{"explicit star", "star", "", "create-plain", "* item"},
		{"star symbol", "*", "", "create-plain", "* item"},
		{"dash config", "dash", "", "create-plain", "- item"},
		{"dash symbol", "-", "", "create-plain", "- item"},
		{"dash is case-insensitive", "DASH", "", "create-plain", "- item"},
		{"unknown value falls back to star", "bogus", "", "create-plain", "* item"},
		{"keep on creation falls back to star default", "keep", "", "create-plain", "* item"},
		{"checkbox bullets always dash by default", "", "", "create-checked", "- [x] item"},
		{"checkbox config star", "", "star", "create-checked", "* [x] item"},
		{"checkbox config dash", "", "dash", "create-checked", "- [x] item"},
		{"converting to plain uses plain config (star)", "", "", "convert-to-plain", "* item"},
		{"converting to plain uses plain config (dash)", "dash", "", "convert-to-plain", "- item"},
		{"converting to plain keep preserves dash", "keep", "", "convert-to-plain", "- item"},
		{"converting to checked uses checkbox config (star)", "", "star", "convert-to-checked", "* [x] item"},
		{"converting to checked keep preserves star", "", "keep", "convert-to-checked", "* [x] item"},
		{"converting to checked keep preserves dash under dash plain", "dash", "keep", "convert-to-checked", "- [x] item"},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}
