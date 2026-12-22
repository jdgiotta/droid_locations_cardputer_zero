package display

import (
	"strings"
	"testing"
)

func TestOpenFBRejectsBadRotation(t *testing.T) {
	for _, r := range []int{45, 91, 360, -2} {
		_, err := OpenFB("/nonexistent", r)
		if err == nil || !strings.Contains(err.Error(), "invalid rotation") {
			t.Errorf("rotate=%d: want invalid rotation error, got %v", r, err)
		}
	}
}
