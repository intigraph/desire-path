// Package feedback prepares privacy-bounded summaries without publishing them.
package feedback

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/scbrown/desire-path/internal/model"
)

// ScrubGroupFields returns only a finite category label and digests of raw text.
// It never copies input substrings into either outward field. Raw reasons stay
// in the existing local desire store. Digests are correlation identifiers, not
// anonymization: low-entropy inputs can be guessed. This helper grants no access
// and sends nothing; a connector must call it before serialization.
func ScrubGroupFields(category, pattern, reason string) (string, string, error) {
	if !model.ValidDesireCategory(category) {
		return "", "", fmt.Errorf("unknown feedback category")
	}
	if category == model.CategoryRejectedCall && strings.TrimSpace(reason) == "" {
		return "", "", fmt.Errorf("rejected-call requires a reason")
	}
	safePattern := fmt.Sprintf("%s:sha256:%x", category, sha256.Sum256([]byte(pattern)))
	safeReason := ""
	if category == model.CategoryRejectedCall {
		safeReason = fmt.Sprintf("rejection:sha256:%x", sha256.Sum256([]byte(reason)))
	}
	return safePattern, safeReason, nil
}
