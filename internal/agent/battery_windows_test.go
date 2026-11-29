//go:build windows

package agent

import "testing"

// The real GetSystemPowerStatus on this machine: it must answer, and the answer must make sense.
func TestRealPowerSource(t *testing.T) {
	st, err := SystemPower().PowerStatus()
	if err != nil {
		t.Fatal(err)
	}
	if st.Percent < -1 || st.Percent > 100 {
		t.Fatalf("percentage %d", st.Percent)
	}
	if !st.HasBattery && st.Percent > 0 && !st.OnAC {
		t.Fatalf("a machine without a battery that is not on AC: %+v", st)
	}
	t.Logf("this machine: %+v", st)
}
