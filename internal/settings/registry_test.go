package settings

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestRegistryMatchesContract(t *testing.T) {
	doc, err := os.ReadFile("../../docs/api-v1.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, _ := strings.Cut(string(doc), "\n## Feature IDs\n")
	section, _, _ = strings.Cut(section, "\n## ")
	var want []string
	for _, m := range regexp.MustCompile("(?m)^\\| `([^`]+)` \\|").FindAllStringSubmatch(section, -1) {
		want = append(want, m[1])
	}
	if len(want) == 0 || !slices.Equal(FeatureIDs, want) {
		t.Fatalf("registry:\n%q\ncontract:\n%q", FeatureIDs, want)
	}
	for _, id := range FeatureIDs {
		if !featureID.MatchString(id) {
			t.Errorf("malformed ID %q", id)
		}
	}
}
