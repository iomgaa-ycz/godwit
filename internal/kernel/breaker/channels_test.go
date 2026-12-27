package breaker

import "testing"

func TestConsecutiveChannel(t *testing.T) {
	for _, tc := range []struct {
		name        string
		seq         string
		state       State
		consecutive int
		epoch       uint64
	}{
		{"four failures do not open", "FFFF", Closed, 4, 0},
		{"the fifth opens", "FFFFF", Open, 5, 1},

		{"a success clears the count", "FFFFSFFFF", Closed, 4, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.run("a", t0, tc.seq)
			s := r.st("a", t0)
			if s.State != tc.state || s.Consecutive != tc.consecutive || s.Epoch != tc.epoch {
				t.Fatalf("status %+v, want %v with %d in a row at epoch %d", s, tc.state, tc.consecutive, tc.epoch)
			}
			if tc.state == Open {
				if want := at(60); !s.Until.Equal(want) || s.ReopenStreak != 0 {
					t.Fatalf("opened until %v with reopen count %d, want t0+60s and 0", s.Until.Sub(t0), s.ReopenStreak)
				}
			} else if !s.Until.IsZero() {
				t.Fatalf("closed with an end of cooldown %v", s.Until)
			}
		})
	}
}

func TestThresholdIsAnArgument(t *testing.T) {
	r := newRig(t)
	for i := 1; i <= 8; i++ {
		r.tb.Write(r.enter("a", t0), t0, Failure, 8)
		want := Closed
		if i == 8 {
			want = Open
		}
		if s := r.st("a", t0); s.State != want || s.Consecutive != i {
			t.Fatalf("after %d failures: %+v, want %v", i, s, want)
		}
	}
}

func TestHealthyWindowHoldsBackConsecutiveChannel(t *testing.T) {
	r := newRig(t)
	r.run("a", t0, "SSSSSSSSSSSSSSSSSSSS")
	for k := 1; k <= 29; k++ {
		r.run("a", t0, "F")
		s := r.st("a", t0)
		if s.State != Closed || s.Consecutive != k || s.Samples != 20+k || s.Failures != k {
			t.Fatalf("after %d failures: %+v, want closed with %d in a row and %d samples", k, s, k, 20+k)
		}
	}
	if got := r.st("a", t0).FailureRate(); got < 0.59 || got >= 0.6 {
		t.Fatalf("rate after 29 failures %v, want 29/49", got)
	}
	r.run("a", t0, "F")
	s := r.st("a", t0)
	if s.State != Open || s.Epoch != 1 || s.ReopenStreak != 1 || !s.Until.Equal(at(60)) || s.Samples != 50 || s.Failures != 30 {
		t.Fatalf("after 30 failures: %+v, want open at epoch 1, one reopen, until t0+60s, 30 of 50", s)
	}
	if r.n(EventOpened) != 1 {
		t.Fatalf("opened %d times, want 1", r.n(EventOpened))
	}
}

func TestFailureRateChannel(t *testing.T) {
	t.Run("ten samples with six failures open it, nine do not", func(t *testing.T) {
		r := newRig(t)

		r.run("a", t0, "FSFSFSFSF")
		if s := r.st("a", t0); s.State != Closed || s.Samples != 9 || s.Failures != 5 {
			t.Fatalf("after 9 attempts: %+v, want closed with 5 of 9", s)
		}

		r.run("a", t0, "F")
		s := r.st("a", t0)
		if s.State != Open || s.ReopenStreak != 1 || s.Epoch != 1 || s.Samples != 10 || s.Failures != 6 {
			t.Fatalf("after 10 attempts: %+v, want open by the rate channel (one reopen)", s)
		}

		if s.Consecutive != DefaultThreshold {
			t.Fatalf("consecutive count %d after opening, want the threshold %d", s.Consecutive, DefaultThreshold)
		}
	})
	t.Run("five failures in ten do not", func(t *testing.T) {
		r := newRig(t)
		r.run("a", t0, "FSFSFSFSFS")
		if s := r.st("a", t0); s.State != Closed || s.Samples != 10 || s.Failures != 5 {
			t.Fatalf("status %+v, want closed with 5 of 10", s)
		}
	})
	t.Run("five in a row at exactly ten samples are held back by the evidence", func(t *testing.T) {
		r := newRig(t)
		r.run("a", t0, "SSSSSFFFFF")
		if s := r.st("a", t0); s.State != Closed || s.Consecutive != 5 || s.Samples != 10 {
			t.Fatalf("status %+v, want closed with 5 in a row of 10 samples", s)
		}
	})
}

func TestWindowRotationDecidesTheRate(t *testing.T) {
	for _, tc := range []struct {
		name string
		last int
		open bool
	}{
		{"the next half window", 35, true},
		{"two half windows on", 65, false},
		{"a long time on", 600, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.run("a", at(5), "FSFSFSFSF")
			r.run("a", at(tc.last), "F")
			s := r.st("a", at(tc.last))
			if tc.open && (s.State != Open || s.Samples != 10) || !tc.open && (s.State != Closed || s.Samples != 1) {
				t.Fatalf("status %+v, want open=%v", s, tc.open)
			}
		})
	}
}

func TestWindowCounts(t *testing.T) {
	r := newRig(t)
	r.run("a", at(5), "FSFS")
	for _, tc := range []struct {
		s        int
		samples  int
		failures int
		note     string
	}{
		{25, 4, 2, "the same half window"},
		{35, 4, 2, "the half window after: the four are the one before"},
		{65, 0, 0, "two half windows on: gone"},
		{25, 4, 2, "reading at a later time did not rotate the window"},
	} {
		if s := r.st("a", at(tc.s)); s.Samples != tc.samples || s.Failures != tc.failures {
			t.Fatalf("at t0+%ds (%s): %d samples, %d failures, want %d and %d", tc.s, tc.note, s.Samples, s.Failures, tc.samples, tc.failures)
		}
	}

	r.run("a", at(35), "S")
	if s := r.st("a", at(35)); s.Samples != 5 || s.Failures != 2 {
		t.Fatalf("at t0+35s: %+v, want 5 samples and 2 failures", s)
	}
	if s := r.st("a", at(65)); s.Samples != 1 || s.Failures != 0 {
		t.Fatalf("at t0+65s: %+v, want the one sample of the half window before", s)
	}
}

func TestClockSetBackFarClearsTheWindow(t *testing.T) {
	r := newRig(t)
	r.run("a", at(3600), "S")
	for s := range 20 {
		r.run("a", at(s), "S")
	}
	r.run("a", at(300), "F")
	if s := r.st("a", at(300)); s.Samples != 1 || s.Failures != 1 {
		t.Fatalf("status %+v, want the one failure alone in the window", s)
	}
}

func TestOlderTimeKeepsTheWindow(t *testing.T) {
	r := newRig(t)
	r.run("a", at(31), "FS")
	r.run("a", at(29), "F")
	if s := r.st("a", at(31)); s.Samples != 3 || s.Failures != 2 {
		t.Fatalf("status %+v, want the three samples kept", s)
	}
}
