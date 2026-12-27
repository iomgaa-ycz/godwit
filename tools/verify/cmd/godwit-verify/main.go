package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/check"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/load"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/report"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/scenario"
)

var errAssert = errors.New("assertions did not hold")

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		usage(stderr)
		return 2
	}
	var err error
	switch args[0] {
	case "run":
		err = runCmd(args[1:], stdout, stderr)
	case "check":
		err = checkCmd(args[1:], stdout, stderr)
	case "parity":
		err = parityCmd(args[1:], stdout, stderr)
	case "scenes":
		for _, n := range scenario.Names() {
			_, _ = fmt.Fprintln(stdout, n)
		}
	default:
		usage(stderr)
		return 2
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "godwit-verify:", err)
		if errors.Is(err, errAssert) {
			return 1
		}
		return 2
	}
	return 0
}

func usage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "usage: godwit-verify run -scene NAME -ingress chat|messages|responses -godwit BIN -out DIR [-private DIR] [-gateway-cpus LIST] [-label TEXT] [-agents N] [-duration D] [-mode open|limits|multi]\n       godwit-verify check -dir RUN -out NEWDIR [-legacy]\n       godwit-verify parity -out FILE [-exploratory] RUN RUN RUN\n       godwit-verify scenes")
}

func runCmd(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	scene := fs.String("scene", "demo", "scene name")
	ingress := fs.String("ingress", load.IngressChat, "chat, messages or responses")
	bin := fs.String("godwit", "", "godwit binary")
	out := fs.String("out", "", "output directory (must not exist)")
	private := fs.String("private", "", "directory for unsanitized diagnostics, outside the run (must not exist; default OUT.private)")
	cpus := fs.String("gateway-cpus", "", "taskset CPU list for the gateway")
	label := fs.String("label", "", "what the binary was built from, such as a commit")
	agents := fs.Int("agents", 0, "tier: number of agents")
	duration := fs.Duration("duration", 0, "tier: length of the run")
	mode := fs.String("mode", "open", "tier: open, limits or multi")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("parse flags: %w", err)
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q: every option goes before it", fs.Arg(0))
	}
	if *bin == "" || *out == "" {
		return errors.New("-godwit and -out are required")
	}
	if !slices.Contains([]string{load.IngressChat, load.IngressMessages, load.IngressResponses}, *ingress) || !slices.Contains([]string{"open", "limits", "multi"}, *mode) {
		return fmt.Errorf("-ingress %q or -mode %q is not one of the known values", *ingress, *mode)
	}
	sc, err := scenario.Get(*scene, *ingress, *agents, *duration, *mode)
	if err != nil {
		return fmt.Errorf("scene: %w", err)
	}
	if sc.Ingress != *ingress {
		return fmt.Errorf("scene %s runs only on the %s ingress, not %s", sc.Name, sc.Ingress, *ingress)
	}
	if err := report.Validate(sc.Name, sc.Expect, sc.Reproduce, sc.Inapplicable); err != nil {
		return fmt.Errorf("scene %s: %w", sc.Name, err)
	}
	isolation, err := isolated()
	if err != nil {
		return err
	}
	abs, err := resolve(*bin)
	if err != nil {
		return err
	}
	dir, priv, err := placement(*out, *private)
	if err != nil {
		return err
	}
	if dir, err = fresh(dir); err != nil {
		return err
	}
	if priv, err = fresh(priv); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("open run directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	if err := record.WriteJSON(root, "scenario.json", sc); err != nil {
		return fmt.Errorf("record the scene: %w", err)
	}
	meta, err := describe(sc, abs, *label, *cpus, dir)
	if err != nil {
		return err
	}
	meta.Isolation = isolation
	runErr := execute(sc, dir, root, abs, *cpus, priv, &meta)
	if err := record.WriteJSON(root, "meta.json", meta); err != nil {
		return errors.Join(runErr, err)
	}
	if err := publishLog(root, priv, dir, abs); err != nil {
		return errors.Join(runErr, err)
	}
	if runErr != nil {
		return runErr
	}
	evalErr := evaluate(root, root, filepath.Base(dir), false, false, stdout)
	if err := scanRoots(root, machineRoots(dir, priv, abs)); err != nil {
		return err
	}
	return evalErr
}

func resolvePath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", path, err)
	}
	dir, rest := abs, ""
	for {
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(r, rest), nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return abs, nil
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
	}
}

func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func placement(out, private string) (string, string, error) {
	o, err := resolvePath(out)
	if err != nil {
		return "", "", err
	}
	if private == "" {
		private = o + ".private"
	}
	p, err := resolvePath(private)
	if err != nil {
		return "", "", err
	}
	if within(o, p) || within(p, o) {
		return "", "", fmt.Errorf("the private directory %s and the run directory %s are equal or nested: unsanitized diagnostics would be published", p, o)
	}
	return o, p, nil
}

func checkCmd(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "run directory (read only)")
	out := fs.String("out", "", "fresh directory for the new verdict (must not exist)")
	legacy := fs.Bool("legacy", false, "read a run recorded before intent markers existed")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("parse flags: %w", err)
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q: every option goes before it", fs.Arg(0))
	}
	if *dir == "" || *out == "" {
		return errors.New("-dir and -out are required; the stored verdict is never overwritten")
	}
	src, err := os.OpenRoot(*dir)
	if err != nil {
		return fmt.Errorf("open run directory: %w", err)
	}
	defer func() { _ = src.Close() }()
	dest, err := fresh(*out)
	if err != nil {
		return err
	}
	dst, err := os.OpenRoot(dest)
	if err != nil {
		return fmt.Errorf("open destination: %w", err)
	}
	defer func() { _ = dst.Close() }()
	return evaluate(src, dst, filepath.Base(dest), true, *legacy, stdout)
}

type checkFile struct {
	CheckerVersion string                        `json:"checker_version"`
	Results        []check.Result                `json:"results"`
	Verdicts       []report.Verdict              `json:"verdicts"`
	Reproductions  map[string]check.Reproduction `json:"reproductions,omitempty"`
	Problems       []string                      `json:"measurement_and_timeline_failures,omitempty"`
	AllAccepted    bool                          `json:"all_accepted"`
}

func (j judged) file() ([]byte, error) {
	b, err := json.MarshalIndent(checkFile{CheckerVersion: check.Version, Results: j.results, Verdicts: j.verdicts, Reproductions: j.repro, Problems: j.missing, AllAccepted: j.ok}, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode the verdict: %w", err)
	}
	return append(b, '\n'), nil
}

type judged struct {
	run      *runData
	results  []check.Result
	verdicts []report.Verdict
	repro    map[string]check.Reproduction
	missing  []string
	ok       bool
}

func judge(rd *runData) judged {
	results := check.Run(rd.in)
	repro := map[string]check.Reproduction{}
	for name, id := range rd.sc.Reproduce {
		repro[name] = check.Reproduce(rd.in, id, name)
	}
	verdicts, ok := report.Judge(results, rd.sc.Expect, rd.sc.Applicable(), repro)
	missing := append(report.Measurements(rd.samples, results, rd.sc.Measure, rd.meta), report.Timeline(rd.meta, rd.in.Shutdown, rd.in.Intents, rd.in.Client, rd.sc.Params.Slack, rd.sc.StopUnderLoad)...)
	if sd := rd.in.Shutdown; sd.Exit != 0 || sd.Killed || sd.SignalErr != "" {
		missing = append(missing, fmt.Sprintf("the gateway did not stop cleanly: exit status %d, killed %t", sd.Exit, sd.Killed))
	}
	return judged{run: rd, results: results, verdicts: verdicts, repro: repro, missing: missing, ok: ok && len(missing) == 0}
}

func evaluate(src, dst *os.Root, name string, compare, legacy bool, stdout io.Writer) error {
	rd, err := loadRun(src, legacy)
	if err != nil {
		return err
	}
	j := judge(rd)
	fresh, err := j.file()
	if err != nil {
		return err
	}
	if err := writeNew(dst, "check.json", fresh); err != nil {
		return fmt.Errorf("record the verdict: %w", err)
	}
	md := report.Markdown(rd.meta, rd.notes, rd.in.Client, rd.in.Upstream, rd.in.Ledger, rd.samples, j.results, j.verdicts, j.ok, j.missing)
	if err := writeNew(dst, "summary.md", []byte(md)); err != nil {
		return err
	}
	pass, fail := 0, 0
	for _, v := range j.verdicts {
		switch {
		case !v.Accepted:
			fail++
			_, _ = fmt.Fprintf(stdout, "NOT ACCEPTED %s: %s (expected %s): %s\n", v.Name, v.Status, v.Expected, v.Detail)
		case v.Reproduced != "":
			pass++
			_, _ = fmt.Fprintf(stdout, "%s %s: %s stays visible as raw result %s\n", check.ExpectedDeviation, v.Reproduced, v.Name, v.Status)
		default:
			pass++
		}
	}
	for _, m := range j.missing {
		_, _ = fmt.Fprintf(stdout, "MEASUREMENT OR TIMELINE FAILURE: %s\n", m)
	}
	ok := j.ok
	if compare {
		stored, err := src.ReadFile("check.json")
		switch {
		case err != nil:
			_, _ = fmt.Fprintf(stdout, "NO FROZEN VERDICT TO COMPARE: %v\n", err)
			ok = false
		case !bytes.Equal(stored, fresh):
			_, _ = fmt.Fprintf(stdout, "DIFFERS FROM THE FROZEN CHECK FILE (this checker %s): results, values, reproductions, failures or acceptance changed\n", check.Version)
			ok = false
		default:
			_, _ = fmt.Fprintln(stdout, "matches the frozen check file byte for byte")
		}
	}
	_, _ = fmt.Fprintf(stdout, "%s: %d checks accepted, %d not accepted; %s; summary %s\n", rd.sc.Name, pass, fail, report.Headline(j.verdicts, j.ok), filepath.Join(name, "summary.md"))
	if !ok {
		return errAssert
	}
	return nil
}

func normalized(sc scenario.Scenario) scenario.Scenario {
	sc.Ingress, sc.Title = "", ""
	sc.Accounts = slices.Clone(sc.Accounts)
	for i := range sc.Accounts {
		sc.Accounts[i].Adapter = ""
	}
	sc.Jobs = slices.Clone(sc.Jobs)
	for i := range sc.Jobs {
		sc.Jobs[i].Ingress = ""
	}
	return sc
}

func parityCmd(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("parity", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", "", "markdown file to write (must not exist)")
	exploratory := fs.Bool("exploratory", false, "compare mixed builds or a partial ingress set, labelled as not release parity")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("parse flags: %w", err)
	}
	if *out == "" || fs.NArg() < 2 {
		return errors.New("parity needs -out and at least two run directories")
	}
	seenDir, seenRun := map[string]bool{}, map[string]bool{}
	var runs []report.Run
	var scenes []scenario.Scenario
	for _, d := range fs.Args() {
		abs, err := filepath.Abs(d)
		if err != nil {
			return fmt.Errorf("resolve %s: %w", d, err)
		}
		if resolved, err := filepath.EvalSymlinks(abs); err == nil {
			abs = resolved
		}
		if seenDir[abs] {
			return fmt.Errorf("%s is given twice", d)
		}
		seenDir[abs] = true
		root, err := os.OpenRoot(abs)
		if err != nil {
			return fmt.Errorf("open %s: %w", d, err)
		}
		rd, err := loadRun(root, false)
		if err != nil {
			_ = root.Close()
			return fmt.Errorf("%s: %w", d, err)
		}
		raw, err := root.ReadFile("check.json")
		_ = root.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", d, err)
		}
		var stored checkFile
		if err := json.Unmarshal(raw, &stored); err != nil {
			return fmt.Errorf("%s: decode check.json: %w", d, err)
		}
		if seenRun[rd.meta.RunID] {
			return fmt.Errorf("%s repeats run %s", d, rd.meta.RunID)
		}
		seenRun[rd.meta.RunID] = true
		j := judge(rd)
		if stored.CheckerVersion != check.Version || rd.meta.CheckerVersion != check.Version {
			return fmt.Errorf("%s was judged by checker %s/%s, this checker is %s: re-run it", d, stored.CheckerVersion, rd.meta.CheckerVersion, check.Version)
		}
		fresh, err := j.file()
		if err != nil {
			return err
		}
		if !bytes.Equal(raw, fresh) {
			return fmt.Errorf("%s: the stored check file differs from the one recomputed from its records (stale verdict)", d)
		}
		runs = append(runs, report.Run{Meta: rd.meta, Verdicts: j.verdicts, Accepted: j.ok, Problems: j.missing, Accounts: report.Behaviour(rd.in), Jobs: report.Jobs(rd.in.Client, rd.in.Ledger, check.Cuts(rd.in)), Witnesses: report.Witnesses(j.results)})
		scenes = append(scenes, rd.sc)
	}
	if !*exploratory {
		if err := releaseSet(runs, scenes); err != nil {
			return err
		}
	}
	md, bad := report.Parity(runs, *exploratory)
	path, err := filepath.Abs(*out)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", *out, err)
	}
	f, err := os.OpenFile(filepath.Clean(path), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("write parity: %w", err)
	}
	_, werr := f.WriteString(md)
	if err := errors.Join(werr, f.Close()); err != nil {
		return fmt.Errorf("write parity: %w", err)
	}
	_, _ = fmt.Fprintf(stdout, "parity %s: %d differing or unaccepted row(s)\n", filepath.Base(path), bad)
	if bad > 0 {
		return fmt.Errorf("%w: %d parity row(s) differ or are not accepted", errAssert, bad)
	}
	return nil
}

func releaseSet(runs []report.Run, scenes []scenario.Scenario) error {
	if len(runs) != 3 {
		return fmt.Errorf("release parity needs exactly three runs, got %d (use -exploratory otherwise)", len(runs))
	}
	ingresses := map[string]bool{}
	for i, r := range runs {
		ingresses[r.Meta.Ingress] = true
		m0 := runs[0].Meta
		switch {
		case r.Meta.BinarySHA256 == "":
			return fmt.Errorf("%s/%s has no binary digest", r.Meta.Scene, r.Meta.Ingress)
		case r.Meta.BinarySHA256 != m0.BinarySHA256:
			return fmt.Errorf("incompatible builds: %s/%s is %s, %s/%s is %s (use -exploratory for mixed builds)", r.Meta.Scene, r.Meta.Ingress, r.Meta.BinarySHA256, m0.Scene, m0.Ingress, m0.BinarySHA256)
		case r.Meta.Scene != m0.Scene || r.Meta.Seed != m0.Seed:
			return fmt.Errorf("different scenes or seeds: %s/%d and %s/%d", r.Meta.Scene, r.Meta.Seed, m0.Scene, m0.Seed)
		case !reflect.DeepEqual(normalized(scenes[i]), normalized(scenes[0])):
			return fmt.Errorf("%s/%s and %s/%s differ in workload or policy beyond the ingress", r.Meta.Scene, r.Meta.Ingress, m0.Scene, m0.Ingress)
		}
	}
	if len(ingresses) != 3 || !ingresses[load.IngressChat] || !ingresses[load.IngressMessages] || !ingresses[load.IngressResponses] {
		return fmt.Errorf("release parity needs chat, messages and responses once each, got %v", slices.Sorted(func(yield func(string) bool) {
			for k := range ingresses {
				if !yield(k) {
					return
				}
			}
		}))
	}
	return nil
}
