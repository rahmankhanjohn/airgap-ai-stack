// Command airgap packs, verifies, deploys, and attests AI bundles for
// environments with no internet egress.
//
//	airgap keygen  --out KEY                  create an ed25519 bundle-signing keypair
//	airgap pack    [--signing-key KEY] <dir>  build manifest.json, optionally sign it
//	airgap verify  [--signing-pubkey PUB] <dir> check files and the manifest signature
//	airgap check                             probe egress; attest air-gap status
//	airgap serve   <dir>                     launch the bundled inference runtime
//	airgap eval    <dir>                     run the bundle eval suite against an endpoint
//	airgap report  <dir>                     write the accreditation markdown report
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/rahmankhanjohn/airgap-ai-stack/internal/bundle"
	"github.com/rahmankhanjohn/airgap-ai-stack/internal/egress"
	"github.com/rahmankhanjohn/airgap-ai-stack/internal/eval"
	"github.com/rahmankhanjohn/airgap-ai-stack/internal/report"
)

const usage = `airgap - AI bundles for environments with no internet egress

Usage (flags before the directory, per Go flag convention):
  airgap keygen   --out KEY                        create an ed25519 bundle-signing keypair (KEY + KEY.pub)
  airgap pack     [--signing-key KEY] <dir>        build manifest.json; signs it with KEY when given
  airgap verify   [--signing-pubkey KEY.pub] <dir> check every file and the manifest signature
  airgap check    [--timeout 5s] [--json]          probe egress; attest air-gap status
  airgap selftest [--port P] [--runtime PATH] <dir> start the runtime, run the eval suite, report PASS/FAIL
  airgap serve    [--port P] [--runtime PATH] [--model FILE] <dir>
  airgap eval     [--endpoint URL] [--port P] [--json] <dir>
  airgap report   [--endpoint URL] [--out FILE] <dir>

Runtime: launch llama-server from the bundle bin/ directory or PATH (the
llama-server flag convention is used; other runtimes are not wired yet). The
binary itself makes no network calls except the probes you ask for (check),
the endpoint you point eval or selftest at, and the runtime's own loopback
listener.`

func main() {
	if len(os.Args) < 2 {
		fmt.Println(usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "keygen":
		err = cmdKeygen(os.Args[2:])
	case "selftest":
		err = cmdSelftest(os.Args[2:])
	case "pack":
		err = cmdPack(os.Args[2:])
	case "verify":
		err = cmdVerify(os.Args[2:])
	case "check":
		err = cmdCheck(os.Args[2:])
	case "serve":
		err = cmdServe(os.Args[2:])
	case "eval":
		err = cmdEval(os.Args[2:])
	case "report":
		err = cmdReport(os.Args[2:])
	case "-h", "--help", "help":
		fmt.Println(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s\n", os.Args[1], usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func fs(args []string) *flag.FlagSet {
	name := "airgap"
	if len(args) > 0 {
		name = args[0]
	}
	return flag.NewFlagSet(name, flag.ExitOnError)
}

func cmdKeygen(args []string) error {
	f := fs(args)
	out := f.String("out", "airgap.signing.key", "path for the private key (the public key lands next to it as KEY.pub)")
	if err := f.Parse(args); err != nil {
		return err
	}
	pub, err := bundle.Keygen(*out)
	if err != nil {
		return err
	}
	fmt.Printf("signing keypair written:\n  private: %s (keep offline, mode 0600)\n  public:  %s.pub (copy this with the bundle)\n  public key: %s\n", *out, *out, pub)
	return nil
}

func cmdPack(args []string) error {
	f := fs(args)
	name := f.String("name", "enclave-bundle", "bundle name")
	runtimeBin := f.String("runtime", "llama-server", "inference runtime binary")
	port := f.Int("port", 8080, "default listen port")
	suite := f.String("eval-suite", "", "path to the eval suite inside the bundle")
	signingKey := f.String("signing-key", "", "ed25519 private key (from keygen); signs manifest.json when given")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() < 1 {
		return fmt.Errorf("usage: airgap pack <dir>")
	}
	root := f.Arg(0)
	m, err := bundle.Pack(root, *name, bundle.RuntimeSpec{
		Binary:     *runtimeBin,
		ListenPort: *port,
		HealthPath: "/health",
	}, *suite)
	if err != nil {
		return err
	}
	fmt.Printf("packed %d files into %s/manifest.json\n", len(m.Files), root)
	for _, fe := range m.Files {
		fmt.Printf("  %-8s %-40s %8d bytes\n", fe.Role, fe.Path, fe.Bytes)
	}
	if *signingKey != "" {
		if err := bundle.SignManifest(*signingKey, root+"/manifest.json"); err != nil {
			return err
		}
		fmt.Printf("signed %s/manifest.json -> %s/manifest.json.sig\n", root, root)
	}
	return nil
}

func cmdVerify(args []string) error {
	f := fs(args)
	jsonOut := f.Bool("json", false, "machine-readable output")
	pubkey := f.String("signing-pubkey", "", "ed25519 public key (.pub from keygen); verifies manifest.json.sig when given")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() < 1 {
		return fmt.Errorf("usage: airgap verify <dir>")
	}
	root := f.Arg(0)
	m, problems, err := bundle.Verify(root)
	if err != nil {
		return err
	}
	sigPath := root + "/manifest.json.sig"
	switch {
	case *pubkey != "":
		if err := bundle.VerifyManifest(*pubkey, root+"/manifest.json", sigPath); err != nil {
			problems = append(problems, err.Error())
		}
	case fileExists(sigPath):
		fmt.Println("note: manifest.json.sig present; pass --signing-pubkey to verify the signature")
	}
	if *jsonOut {
		out := struct {
			Files    int      `json:"files"`
			Problems []string `json:"problems"`
			Pass     bool     `json:"pass"`
		}{len(m.Files), problems, len(problems) == 0}
		return json.NewEncoder(os.Stdout).Encode(out)
	}
	fmt.Printf("bundle %s: %d files\n", m.Name, len(m.Files))
	if len(problems) == 0 {
		fmt.Println("verify: PASS - every file present, every hash matches")
		return nil
	}
	fmt.Println("verify: FAIL")
	for _, p := range problems {
		fmt.Println("  " + p)
	}
	return fmt.Errorf("%d verification problems", len(problems))
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func cmdCheck(args []string) error {
	f := fs(args)
	timeout := f.Duration("timeout", 6*time.Second, "per-probe budget")
	jsonOut := f.Bool("json", false, "machine-readable output")
	if err := f.Parse(args); err != nil {
		return err
	}
	sum := egress.Check(*timeout)
	if *jsonOut {
		return json.NewEncoder(os.Stdout).Encode(sum)
	}
	fmt.Printf("egress check at %s\n", sum.At.Format(time.RFC3339))
	for _, p := range sum.Probes {
		state := "UNREACHABLE"
		if p.OK {
			state = "REACHABLE"
		}
		detail := p.Error
		if detail == "" {
			detail = p.Latency
		}
		fmt.Printf("  %-8s %-24s %-12s %s\n", p.Probe, p.Target, state, detail)
	}
	fmt.Println("verdict:", sum.Verdict)
	if !sum.AirGap {
		return fmt.Errorf("egress detected: this host is not air-gapped")
	}
	return nil
}

// resolveRuntime finds the runtime binary: an explicit path, PATH lookup, or
// the bundle's bin/ directory.
func resolveRuntime(root string, m *bundle.Manifest, runtimePath string) (string, error) {
	bin := runtimePath
	if bin == "" {
		bin = m.Runtime.Binary
	}
	if path, err := exec.LookPath(bin); err == nil {
		return path, nil
	}
	cand := filepath.Join(root, "bin", bin)
	if _, statErr := os.Stat(cand); statErr == nil {
		return cand, nil
	}
	return "", fmt.Errorf("runtime %q not found in PATH or %s/bin", bin, root)
}

// resolveModel returns the model file to serve: an explicit override or the
// first file with the "model" role in the manifest.
func resolveModel(root string, m *bundle.Manifest, override string) (string, error) {
	if override != "" {
		return override, nil
	}
	for _, fe := range m.Files {
		if fe.Role == "model" {
			return root + "/" + fe.Path, nil
		}
	}
	return "", errors.New("bundle has no model file; pass --model")
}

// startRuntimeServer execs the runtime with llama-server's flag convention on
// the given listen address.
func startRuntimeServer(path, modelFile, listen string) (*exec.Cmd, error) {
	host, portStr, err := net.SplitHostPort(listen)
	if err != nil {
		return nil, fmt.Errorf("listen address: %w", err)
	}
	cmd := exec.Command(path, "-m", modelFile, "--host", host, "--port", portStr)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start runtime: %w", err)
	}
	return cmd, nil
}

// waitForHealth polls the endpoint's /health with the same stepped cadence as
// Playwright's pollers: read at once, then pause between reads. Returns true
// on the first success.
func waitForHealth(endpoint string, attempts int, pause time.Duration) bool {
	for i := 0; i < attempts; i++ {
		resp, err := http.Get(endpoint)
		if err == nil {
			resp.Body.Close()
			return true
		}
		time.Sleep(pause)
	}
	return false
}

// stopRuntime shuts the runtime down gracefully, killing it if it ignores the
// interrupt for 10 seconds.
func stopRuntime(cmd *exec.Cmd) {
	fmt.Println("shutting down runtime")
	_ = cmd.Process.Signal(os.Interrupt)
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
	}
}

func cmdServe(args []string) error {
	f := fs(args)
	port := f.Int("port", 8080, "listen port")
	runtimePath := f.String("runtime", "", "path to runtime binary (default: bundle manifest / PATH)")
	model := f.String("model", "", "model file override (default: first model in manifest)")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() < 1 {
		return fmt.Errorf("usage: airgap serve <dir>")
	}
	root := f.Arg(0)
	m, problems, err := bundle.Verify(root)
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		return fmt.Errorf("bundle failed verification (%d problems); refusing to serve", len(problems))
	}
	path, err := resolveRuntime(root, m, *runtimePath)
	if err != nil {
		return err
	}
	modelFile, err := resolveModel(root, m, *model)
	if err != nil {
		return err
	}
	listen := fmt.Sprintf("127.0.0.1:%d", *port)
	cmd, err := startRuntimeServer(path, modelFile, listen)
	if err != nil {
		return err
	}
	fmt.Printf("runtime pid %d, model %s, listening on http://%s\n", cmd.Process.Pid, modelFile, listen)

	health := "http://" + listen + "/health"
	if waitForHealth(health, 60, 500*time.Millisecond) {
		fmt.Println("runtime healthy:", health)
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	stopRuntime(cmd)
	return nil
}

// cmdSelftest is the single-command operator validation: verify the bundle,
// start the runtime, wait for health, and run the bundle's own eval suite
// against it. Exit 0 means the deployment is ready for use.
func cmdSelftest(args []string) error {
	f := fs(args)
	port := f.Int("port", 8123, "listen port for the self-test runtime")
	runtimePath := f.String("runtime", "", "path to runtime binary (default: bundle manifest / PATH)")
	model := f.String("model", "", "model file override (default: first model in manifest)")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() < 1 {
		return fmt.Errorf("usage: airgap selftest <dir>")
	}
	root := f.Arg(0)
	m, problems, err := bundle.Verify(root)
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		return fmt.Errorf("bundle failed verification (%d problems)", len(problems))
	}
	path, err := resolveRuntime(root, m, *runtimePath)
	if err != nil {
		return err
	}
	modelFile, err := resolveModel(root, m, *model)
	if err != nil {
		return err
	}
	listen := fmt.Sprintf("127.0.0.1:%d", *port)
	cmd, err := startRuntimeServer(path, modelFile, listen)
	if err != nil {
		return err
	}
	fmt.Printf("selftest: runtime pid %d on http://%s\n", cmd.Process.Pid, listen)
	defer stopRuntime(cmd)
	if !waitForHealth("http://"+listen+"/health", 60, 500*time.Millisecond) {
		return fmt.Errorf("selftest: runtime did not become healthy within 30s")
	}
	fmt.Println("selftest: runtime healthy")
	suitePath := m.EvalSuite
	if suitePath == "" {
		for _, fe := range m.Files {
			if fe.Role == "eval" {
				suitePath = fe.Path
				break
			}
		}
	}
	if suitePath == "" {
		fmt.Println("selftest: PASS (runtime healthy; bundle has no eval suite to run)")
		return nil
	}
	suite, err := eval.LoadSuite(root + "/" + suitePath)
	if err != nil {
		return err
	}
	rep, err := eval.Run(suite, "http://"+listen, "", 120*time.Second)
	if err != nil {
		return err
	}
	for _, r := range rep.Results {
		verdict := "PASS"
		detail := ""
		if !r.Passed {
			verdict = "FAIL"
			detail = fmt.Sprintf("%v", r.Failures)
		}
		if r.Error != "" {
			verdict = "ERROR"
			detail = r.Error
		}
		fmt.Printf("selftest: %-6s %-28s %s\n", verdict, r.ID, detail)
	}
	fmt.Printf("selftest: score %d/%d (%.0f%%)\n", rep.Passed, rep.Total, rep.Score*100)
	if rep.Failed > 0 || rep.Passed == 0 {
		return fmt.Errorf("selftest: eval suite failed")
	}
	fmt.Println("selftest: PASS - deployment ready")
	return nil
}

func cmdEval(args []string) error {
	f := fs(args)
	endpoint := f.String("endpoint", "", "OpenAI-compatible endpoint (default: http://127.0.0.1:<port>)")
	port := f.Int("port", 8080, "default port when --endpoint is not given")
	jsonOut := f.Bool("json", false, "machine-readable output")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() < 1 {
		return fmt.Errorf("usage: airgap eval <dir>")
	}
	root := f.Arg(0)
	m, _, err := bundle.Verify(root)
	if err != nil {
		return err
	}
	suitePath := m.EvalSuite
	if suitePath == "" {
		// first eval file in the bundle
		for _, fe := range m.Files {
			if fe.Role == "eval" {
				suitePath = fe.Path
				break
			}
		}
	}
	if suitePath == "" {
		return fmt.Errorf("bundle has no eval suite; pass --eval-suite at pack time")
	}
	ep := *endpoint
	if ep == "" {
		p := m.Runtime.ListenPort
		if p == 0 {
			p = *port
		}
		ep = fmt.Sprintf("http://127.0.0.1:%d", p)
	}
	suite, err := eval.LoadSuite(root + "/" + suitePath)
	if err != nil {
		return err
	}
	rep, err := eval.Run(suite, ep, "", 120*time.Second)
	if err != nil {
		return err
	}
	if *jsonOut {
		return json.NewEncoder(os.Stdout).Encode(rep)
	}
	fmt.Printf("eval suite %s against %s\n", rep.Suite, rep.Endpoint)
	for _, r := range rep.Results {
		verdict := "PASS"
		detail := ""
		if !r.Passed {
			verdict = "FAIL"
			detail = fmt.Sprintf("%v", r.Failures)
		}
		if r.Error != "" {
			verdict = "ERROR"
			detail = r.Error
		}
		fmt.Printf("  %-28s %-6s %8s %s\n", r.ID, verdict, r.Duration, detail)
	}
	fmt.Printf("score: %d/%d (%.0f%%)\n", rep.Passed, rep.Total, rep.Score*100)
	if rep.Failed > 0 || rep.Passed == 0 {
		return fmt.Errorf("eval suite failed")
	}
	return nil
}

func cmdReport(args []string) error {
	f := fs(args)
	endpoint := f.String("endpoint", "", "eval endpoint (optional: skips eval section)")
	out := f.String("out", "", "output file (default: stdout)")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() < 1 {
		return fmt.Errorf("usage: airgap report <dir>")
	}
	root := f.Arg(0)
	m, problems, err := bundle.Verify(root)
	if err != nil {
		return err
	}
	in := report.Input{
		Bundle:    m,
		BundleDir: root,
		Problems:  problems,
		Host:      runtime.GOOS + "/" + runtime.GOARCH,
	}
	if *endpoint != "" {
		if m.EvalSuite == "" {
			for _, fe := range m.Files {
				if fe.Role == "eval" {
					m.EvalSuite = fe.Path
					break
				}
			}
		}
		if m.EvalSuite != "" {
			if suite, err := eval.LoadSuite(root + "/" + m.EvalSuite); err == nil {
				if rep, err := eval.Run(suite, *endpoint, "", 120*time.Second); err == nil {
					in.Eval = rep
				} else {
					in.Notes = fmt.Sprintf("eval skipped: %v\n", err)
				}
			}
		}
	}
	in.Egress = ptr(egress.Check(6 * time.Second))
	md := report.Markdown(in)
	if *out == "" {
		fmt.Print(md)
		return nil
	}
	if err := os.WriteFile(*out, []byte(md), 0o644); err != nil {
		return err
	}
	fmt.Println("report written:", *out)
	return nil
}

func ptr[T any](v T) *T { return &v }
