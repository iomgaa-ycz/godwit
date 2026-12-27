package check

import (
	"fmt"
	"slices"
	"sort"
	"strconv"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/fakeup"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

const maxFrames = 1 << 20

var inferenceKinds = []string{fakeup.KindOK, fakeup.KindRate429, fakeup.KindErr5xx, fakeup.KindDead, fakeup.KindHang, fakeup.KindDropBefore, fakeup.KindDropMid, fakeup.KindEmpty}

func content(u *record.Upstream) bool {
	return u.FirstNS > 0 || u.ContentFrames > 0 || u.ContentBytes > 0
}

func refusal(u *record.Upstream, statusOK bool, want string) string {
	switch {
	case !statusOK:
		return fmt.Sprintf("%s with HTTP %d, the fixture answers it with %s", u.Fault, u.Status, want)
	case u.CutByUs || u.CutByKill || u.GoneEarly || content(u) || u.LastNS == 0:
		return fmt.Sprintf("%s with HTTP %d also carries a cut, a departure, content or no answer time", u.Fault, u.Status)
	}
	return ""
}

func Observation(u *record.Upstream) string {
	switch u.Fault {
	case fakeup.KindRate429:
		return refusal(u, u.Status == 429, "429")
	case fakeup.KindDead:
		return refusal(u, u.Status == 401, "401")
	case fakeup.KindErr5xx:
		if u.Draw != nil {
			want := fakeup.ErrorStatus(u.Draw.Mode)
			return refusal(u, u.Status == want, strconv.Itoa(want))
		}
		return refusal(u, u.Status >= 500 && u.Status < 600, "a 5xx status")
	case fakeup.KindOK, fakeup.KindEmpty, fakeup.KindDropBefore, fakeup.KindDropMid, fakeup.KindHang:
		return streamed(u)
	}
	return fmt.Sprintf("unknown fault kind %q", u.Fault)
}

func streamed(u *record.Upstream) string {
	limit := -1
	if u.ContentFrames < 0 || u.ContentFrames > maxFrames {
		return fmt.Sprintf("%s: %d frames, more than the %d any answer of this fixture has", u.Fault, u.ContentFrames, maxFrames)
	}
	if u.Draw != nil {
		limit = fakeup.Frames(u.Fault, u.Stream, u.Draw.Mode)
		if want := fakeup.Bytes(u.ContentFrames); u.ContentBytes != want {
			return fmt.Sprintf("%s: %d content bytes in %d frames, the fixture's tokens make %d", u.Fault, u.ContentBytes, u.ContentFrames, want)
		}
	}
	dropped := u.Stream && (u.Fault == fakeup.KindDropBefore || u.Fault == fakeup.KindDropMid)
	switch {
	case u.Status != 0 && u.Status != 200:
		return fmt.Sprintf("%s with HTTP %d, the fixture streams it with 200", u.Fault, u.Status)
	case u.Status == 0 && content(u):
		return fmt.Sprintf("%s: content without a status", u.Fault)
	case limit >= 0 && u.ContentFrames > limit:
		return fmt.Sprintf("%s: %d frames, its mode sends at most %d", u.Fault, u.ContentFrames, limit)
	case u.CutByKill && !u.CutByUs:
		return fmt.Sprintf("%s: cut by a kill but not cut", u.Fault)
	case u.CutByKill:
		if u.LastNS == 0 {
			return fmt.Sprintf("%s: a kill cut without a cut time", u.Fault)
		}
		return ""
	case u.GoneEarly:
		if u.CutByUs || u.LastNS != 0 {
			return fmt.Sprintf("%s: the gateway went away from a cut or finished answer", u.Fault)
		}
		return ""
	case u.Fault == fakeup.KindHang:
		return "hang: ended without a kill or the gateway going away"
	case u.Status != 200 || u.LastNS == 0:
		return fmt.Sprintf("%s with HTTP %d: neither finished, cut by the fixture, cut by a kill nor left by the gateway", u.Fault, u.Status)
	case u.CutByUs && !dropped:
		return fmt.Sprintf("%s: cut by the fixture, which cuts only dropped streams", u.Fault)
	case u.CutByUs && limit >= 0 && u.ContentFrames != limit:
		return fmt.Sprintf("%s: cut after %d frames, its mode cuts after %d", u.Fault, u.ContentFrames, limit)
	case u.CutByUs && limit < 0 && (u.Fault == fakeup.KindDropBefore) == content(u):
		return fmt.Sprintf("%s: cut with content %v", u.Fault, content(u))
	case u.CutByUs:
		return ""
	case dropped:
		return fmt.Sprintf("%s: a dropped stream finished uncut", u.Fault)
	case limit >= 0 && u.ContentFrames != limit:
		return fmt.Sprintf("%s: finished after %d frames, its mode sends %d", u.Fault, u.ContentFrames, limit)
	}
	return ""
}

func (w *world) observe() {
	j := &w.join
	for i := range w.in.Upstream {
		u := &w.in.Upstream[i]
		if u.Account == "" || !w.knownAccount(u.Account) || u.Fault == fakeup.KindUnknownKey || u.Fault == fakeup.KindUnknownURL {
			continue
		}
		if why := Observation(u); why != "" {
			j.note("upstream_row_inconsistent", u.RequestID+" on "+u.Account+": "+why)
		}
	}
	if w.in.Legacy || w.in.Modes == nil {
		return
	}
	byAcct := map[string][]*record.Upstream{}
	for i := range w.in.Upstream {
		u := &w.in.Upstream[i]
		switch {
		case u.Draw != nil:
			byAcct[u.Account] = append(byAcct[u.Account], u)
		case u.Account != "" && w.knownAccount(u.Account) && slices.Contains(inferenceKinds, u.Fault):
			j.note("upstream_row_without_draw", fmt.Sprintf("%s on %s carries no draw record: written before checker %s, re-run it", u.RequestID, u.Account, Version))
		}
	}
	for _, acct := range sortedKeys(byAcct) {
		w.replay(acct, byAcct[acct])
	}
}

func (w *world) replay(acct string, us []*record.Upstream) {
	j := &w.join
	line, ok := w.in.Modes[acct]
	if !ok || len(line) == 0 {
		j.note("draw_on_unscripted_account", fmt.Sprintf("%s drew for %q, which has no mode in the scene", us[0].RequestID, acct))
		return
	}
	sort.SliceStable(us, func(a, b int) bool { return us[a].Draw.Ordinal < us[b].Draw.Ordinal })
	cur := 0
	for k, u := range us {
		if u.Draw.Ordinal != uint64(k) {
			j.note("draw_ordinal_out_of_sequence", fmt.Sprintf("%s on %s has ordinal %d where %d is due: a request is missing, repeated or renumbered", u.RequestID, acct, u.Draw.Ordinal, k))
			return
		}
		next := w.modeAt(line, cur, u)
		if next < 0 {
			j.note("draw_mode_not_scripted", fmt.Sprintf("%s on %s (ordinal %d, %.3fs to %.3fs) ran under a mode the scene does not give the account then", u.RequestID, acct, k, float64(u.ArriveNS)/1e9, float64(u.EndNS)/1e9))
			return
		}
		cur = next
		if want := fakeup.Pick(w.in.Seed, acct, u.Draw.Ordinal, u.Draw.Mode); u.Fault != want {
			j.note("fault_differs_from_draw", fmt.Sprintf("%s on %s is labelled %s, ordinal %d under its mode draws %s", u.RequestID, acct, u.Fault, k, want))
		}
	}
}

func (w *world) modeAt(line []ModeStep, cur int, u *record.Upstream) int {
	slack := int64(w.in.Params.Slack)
	for k := cur; k < len(line); k++ {
		switch {
		case line[k].Mode != u.Draw.Mode:
		case k > 0 && u.EndNS < int64(line[k].At):
		case k+1 < len(line) && u.ArriveNS >= int64(line[k+1].At)+slack:
		default:
			return k
		}
	}
	return -1
}
