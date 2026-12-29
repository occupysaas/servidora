package portal

import (
	"strings"
	"testing"
)

func TestBrandingValidate(t *testing.T) {
	t.Parallel()
	valid := Branding{
		Name:         "  Acme Help Desk  ",
		Logo:         "/assets/logo.svg",
		Color:        "#1f9d57",
		KnowledgeURL: "https://docs.example.com/help",
	}
	got, err := valid.Validate()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Name != "Acme Help Desk" || got.Logo != "/assets/logo.svg" || got.Color != "#1f9d57" || got.KnowledgeURL != "https://docs.example.com/help" {
		t.Errorf("got %+v", got)
	}

	cases := []struct {
		name string
		in   Branding
	}{
		{"name too long", Branding{Name: strings.Repeat("a", maxBrandName+1)}},
		{"external logo", Branding{Logo: "https://evil.example/logo.png"}},
		{"protocol relative logo", Branding{Logo: "//evil.example/logo.png"}},
		{"logo path traversal", Branding{Logo: "/assets/../secret.png"}},
		{"logo whitespace", Branding{Logo: "/assets/my logo.png"}},
		{"bad color short", Branding{Color: "#fff"}},
		{"bad color css injection", Branding{Color: "#111111;background:url(x)"}},
		{"javascript knowledge url", Branding{KnowledgeURL: "javascript:alert(1)"}},
		{"knowledge url with credentials", Branding{KnowledgeURL: "https://user:pass@docs.example.com"}},
		{"knowledge url missing host", Branding{KnowledgeURL: "https:///path"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := tc.in.Validate(); err == nil {
				t.Errorf("expected error for %+v", tc.in)
			}
		})
	}
}
