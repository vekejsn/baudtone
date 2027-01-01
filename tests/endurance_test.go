//go:build soak && endurance

package tests

import "testing"

func TestEndurance10MiB(t *testing.T)  { retrainTransfer(t, 10<<20) }
func TestEndurance100MiB(t *testing.T) { retrainTransfer(t, 100<<20) }
