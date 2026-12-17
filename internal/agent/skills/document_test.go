package skills

import (
	"errors"
	"testing"
)

func TestDocumentYAMLStringFields(t *testing.T) {
	for _, description := range []string{"true", "2026-01-01", "检查: 依赖\n保留 # 注释"} {
		raw, err := NewDocument("review", description, "Review the diff.")
		if err != nil {
			t.Fatal(err)
		}
		doc, err := parseDocument(raw)
		if err != nil || doc.Name != "review" || doc.Description != description || doc.Body != "Review the diff." {
			t.Fatalf("round trip %q: doc=%+v err=%v", description, doc, err)
		}
	}

	for _, value := range []string{"true", "2026-01-01", "[review]"} {
		raw := []byte("---\nname: review\ndescription: " + value + "\n---\nReview the diff.")
		if _, err := parseDocument(raw); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted non-string description %q: %v", value, err)
		}
	}
}
