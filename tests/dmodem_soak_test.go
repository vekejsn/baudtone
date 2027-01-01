//go:build dmodem && unix && soak

package tests

import (
	"testing"

	bt "baudtone"
)

func TestDModemSoak(t *testing.T) {
	for role, peer := range []string{"answer", "dial"} {
		t.Run("peer-"+peer, func(t *testing.T) {
			t.Parallel()
			call(t, bt.Config{Standard: bt.V32bis, Role: bt.Role(role)}, peer, "V32B", 14400, true, 1<<20)
		})
	}
}
