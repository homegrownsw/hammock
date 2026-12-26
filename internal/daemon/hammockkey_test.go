package daemon

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"google.golang.org/protobuf/proto"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
	"github.com/homegrownsw/hammock/internal/state"
)

// fakeKeyHelper stands in for helpers/key (the Secure Enclave and Touch
// ID) when the test binary runs as it: the key is a P-256 key in a file,
// Touch ID answers as HMK_TEST_TOUCH says (allow, allow-window: allow with
// an agent's window box ticked, allow-rule: allow for 8 hours in the
// Group, deny, or wait to be withdrawn), and a phone's approval is checked
// as the real helper does. A window's token is "tok:<pane>", with ":agent"
// for an agent's. Rules are kept in a file, and checked as the real
// helper does.
// Like the real one, it takes its request from the daemon that ran it
// (--daemon: keyHelperFetch), never from its arguments or stdin.
func fakeKeyHelper() int {
	dir := os.Getenv("HMK_TEST_KEY_HELPER")
	fail := func(code int, msg string) int { fmt.Fprintln(os.Stderr, msg); return code }
	if len(os.Args) != 3 || os.Args[1] != "--daemon" {
		return fail(1, "usage: --daemon <name>")
	}
	b, from, err := keyHelperFetch(os.Args[2], 5*time.Second)
	if err != nil {
		return fail(1, err.Error())
	}
	if from != os.Getppid() {
		return fail(1, "a request from something other than the daemon")
	}
	var req struct {
		V       int            `json:"v"`
		Command string         `json:"command"`
		Input   map[string]any `json:"input"`
	}
	if err := json.Unmarshal(b, &req); err != nil || req.V != keyHelperProtocol {
		return fail(1, "a request of another version")
	}
	cmd, in := req.Command, req.Input
	_ = os.WriteFile(filepath.Join(dir, "last-"+cmd), b, 0o600)
	keyPath, apprPath, rulesPath := filepath.Join(dir, "key.pem"), filepath.Join(dir, "approvers.json"), filepath.Join(dir, "rules.json")
	touch := func() int {
		switch os.Getenv("HMK_TEST_TOUCH") {
		case "allow", "allow-window", "allow-rule":
			return 0
		case "wait":
			ch := make(chan os.Signal, 1)
			signal.Notify(ch, syscall.SIGTERM)
			<-ch
			return 2
		case "unavailable":
			return 1
		}
		if os.Getenv("HMK_TEST_TOUCH") == "deny" {
			return 2
		}
		return 2
	}
	loadKey := func() *ecdsa.PrivateKey {
		b, err := os.ReadFile(keyPath)
		if err != nil {
			return nil
		}
		blk, _ := pem.Decode(b)
		k, _ := x509.ParseECPrivateKey(blk.Bytes)
		return k
	}
	var approvers []map[string]any
	if b, err := os.ReadFile(apprPath); err == nil {
		_ = json.Unmarshal(b, &approvers)
	}
	var rules []map[string]any
	if b, err := os.ReadFile(rulesPath); err == nil {
		_ = json.Unmarshal(b, &rules)
	}
	live := func() []any {
		var l []any
		for _, r := range rules {
			if u := int64(r["until"].(float64)); u == 0 || u > time.Now().UnixMilli() {
				l = append(l, r)
			}
		}
		return l
	}
	saveRules := func(l []any) {
		b, _ := json.Marshal(l)
		_ = os.WriteFile(rulesPath, b, 0o600)
	}
	status := func() map[string]any {
		k := loadKey()
		if k == nil {
			return map[string]any{"exists": false, "enclave": true}
		}
		raw, _ := k.PublicKey.ECDH()
		var list []any
		for _, a := range approvers {
			list = append(list, map[string]any{"id": a["id"], "name": a["name"], "key": a["key"]})
		}
		id := sha256.Sum256(raw.Bytes())
		return map[string]any{"exists": true, "enclave": true, "public_key": base64.StdEncoding.EncodeToString(raw.Bytes()),
			"key_id": hex.EncodeToString(id[:]), "approvers": list, "created": 1, "rules": live()}
	}
	out := func(m map[string]any) int { _ = json.NewEncoder(os.Stdout).Encode(m); return 0 }
	switch cmd {
	case "status":
		return out(status())
	case "create":
		if c := touch(); c != 0 {
			return fail(c, "not allowed")
		}
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		der, _ := x509.MarshalECPrivateKey(k)
		_ = os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600)
		for _, a := range anySlice(in["approvers"]) {
			approvers = append(approvers, a.(map[string]any))
		}
		b, _ := json.Marshal(approvers)
		_ = os.WriteFile(apprPath, b, 0o600)
		return out(status())
	case "add-approver":
		if c := touch(); c != 0 {
			return fail(c, "not allowed")
		}
		approvers = append(approvers, in["approver"].(map[string]any))
		b, _ := json.Marshal(approvers)
		_ = os.WriteFile(apprPath, b, 0o600)
		return out(status())
	case "remove-rule":
		var l []any
		for _, r := range live() {
			if r.(map[string]any)["id"] != in["id"] {
				l = append(l, r)
			}
		}
		saveRules(l)
		rules = nil
		for _, r := range l {
			rules = append(rules, r.(map[string]any))
		}
		return out(status())
	case "sign":
		k := loadKey()
		if k == nil {
			return fail(1, "there's no Hammock Key")
		}
		data, _ := base64.StdEncoding.DecodeString(in["data"].(string))
		pane, _ := in["pane"].(string)
		agent := in["agent"] == true
		group, _ := in["group"].(string)
		kind := ""
		if group != "" {
			kind = ruleKind(data)
		}
		var ruleUntil int64
		ruleMade := false
		ruleBy := ""
		tok := "tok:" + pane
		if agent {
			tok += ":agent"
		}
		window := false
		switch {
		case in["token"] != nil:
			if in["token"] != tok {
				return fail(2, "that approval has run out")
			}
		case in["rule"] != nil:
			ok := false
			for _, r := range live() {
				r := r.(map[string]any)
				ok = ok || (r["id"] == in["rule"] && r["group"] == group && r["agent"] == agent && r["kind"] == kind && kind != "")
			}
			if !ok {
				return fail(2, "no rule covers that")
			}
		case in["approval"] != nil:
			a := in["approval"].(map[string]any)
			var key *ecdsa.PublicKey
			for _, ap := range approvers {
				if ap["id"] == a["approver"] {
					raw, _ := base64.StdEncoding.DecodeString(ap["key"].(string))
					key, _ = ecdsa.ParseUncompressedPublicKey(elliptic.P256(), raw)
					ruleBy, _ = ap["name"].(string)
				}
			}
			if key == nil {
				return fail(1, "that device can't approve the Hammock Key")
			}
			sum := sha256.Sum256(data)
			raw, _ := k.PublicKey.ECDH()
			id := sha256.Sum256(raw.Bytes())
			msg := approvalMessage(hex.EncodeToString(id[:]), a["request"].(string), hex.EncodeToString(sum[:]), a["scope"].(string), pane, int64(a["expires"].(float64)))
			if a["scope"] == "rule" {
				until := int64(a["until"].(float64))
				always := a["always"] == true
				if always {
					until = 0
				}
				if a["group"] != group || kind == "" || (!always && until-time.Now().UnixMilli() > (24*time.Hour+5*time.Minute).Milliseconds()) ||
					(always && !canAlways(kind)) {
					return fail(1, "no rule can cover that")
				}
				msg = ruleApprovalMessage(hex.EncodeToString(id[:]), a["request"].(string), hex.EncodeToString(sum[:]), pane, int64(a["expires"].(float64)), group, until)
				ruleUntil, ruleMade = until, true
			}
			sig, _ := base64.StdEncoding.DecodeString(a["signature"].(string))
			h := sha256.Sum256(msg)
			if !ecdsa.VerifyASN1(key, h[:], sig) {
				return fail(1, "the approval's signature doesn't check out")
			}
			window = a["scope"] == "window"
		default:
			if c := touch(); c != 0 {
				return fail(c, "not allowed")
			}
			// An agent's window only with its box ticked.
			window = in["window"] == true && (!agent || os.Getenv("HMK_TEST_TOUCH") == "allow-window")
			if os.Getenv("HMK_TEST_TOUCH") == "allow-rule" && kind != "" {
				window, ruleUntil, ruleMade, ruleBy = false, time.Now().Add(8*time.Hour).UnixMilli(), true, "this Mac"
			}
		}
		h := sha256.Sum256(data)
		r, s, _ := ecdsa.Sign(rand.Reader, k, h[:])
		raw := make([]byte, 64)
		r.FillBytes(raw[:32])
		s.FillBytes(raw[32:])
		res := map[string]any{"signature": base64.StdEncoding.EncodeToString(raw)}
		if window && pane != "" {
			length := 10 * time.Minute
			if agent {
				length = 5 * time.Minute
			}
			res["token"], res["until"] = tok, time.Now().Add(length).UnixMilli()
		}
		if ruleMade {
			id := fmt.Sprintf("kr_%d", time.Now().UnixNano())
			saveRules(append(live(), map[string]any{"id": id, "group": group, "group_name": in["group_name"], "agent": agent, "kind": kind,
				"until": ruleUntil, "created": time.Now().UnixMilli(), "by": ruleBy}))
			res["rule"], res["rule_until"] = id, ruleUntil
		}
		return out(res)
	}
	return fail(1, "unknown command "+cmd)
}

// approvalMessage is what a phone signs (the helper's approvalMessage,
// HammockKeyApproval.message on the phone: TestApprovalMessageVector and
// HammockKeyTests check the same vector).
func approvalMessage(key, request, dataHash, scope, pane string, expires int64) []byte {
	return fmt.Appendf(nil, "hmk-key-approval-v2\n%s\n%s\n%s\n%s\n%s\n%d", key, request, dataHash, scope, pane, expires)
}

// ruleApprovalMessage is what a phone signs to approve a request and make
// a rule for its Group until then.
// until 0: until you end it ("always").
func ruleApprovalMessage(key, request, dataHash, pane string, expires int64, group string, until int64) []byte {
	if until == 0 {
		return fmt.Appendf(approvalMessage(key, request, dataHash, "rule", pane, expires), "\n%s\nalways", group)
	}
	return fmt.Appendf(approvalMessage(key, request, dataHash, "rule", pane, expires), "\n%s\n%d", group, until)
}

func TestApprovalMessageVector(t *testing.T) {
	want := "hmk-key-approval-v2\nk1\nfk_1\nab\nwindow\npn_1\n123"
	if got := string(approvalMessage("k1", "fk_1", "ab", "window", "pn_1", 123)); got != want {
		t.Fatalf("%q", got)
	}
	want = "hmk-key-approval-v2\nk1\nfk_1\nab\nrule\npn_1\n123\ngp_1\n456"
	if got := string(ruleApprovalMessage("k1", "fk_1", "ab", "pn_1", 123, "gp_1", 456)); got != want {
		t.Fatalf("%q", got)
	}
	want = "hmk-key-approval-v2\nk1\nfk_1\nab\nrule\npn_1\n123\ngp_1\nalways"
	if got := string(ruleApprovalMessage("k1", "fk_1", "ab", "pn_1", 123, "gp_1", 0)); got != want {
		t.Fatalf("%q", got)
	}
}

// useFakeKeyHelper points the daemon at fakeKeyHelper, with its key in a
// scratch dir, Touch ID answering as touch says.
func useFakeKeyHelper(t *testing.T, touch string) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the Hammock Key is the Mac's")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HMK_TEST_KEY_HELPER", t.TempDir())
	t.Setenv("HMK_TEST_TOUCH", touch)
	oldPath, oldBeta := keyHelperPath, keyHelperBeta
	keyHelperPath = func() string { return exe }
	keyHelperBeta = func() bool { return false }
	t.Cleanup(func() { keyHelperPath, keyHelperBeta = oldPath, oldBeta })
}

func keyStatus(t *testing.T, d *Daemon, op pb.HammockKeyCommand_Op, device string) *pb.HammockKeyStatus {
	t.Helper()
	st, err := d.hammockKey.command(&pb.HammockKeyCommand{Op: op, DeviceId: device})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// A phone that may approve: paired, its approval key sent, let approve.
func addPhone(t *testing.T, d *Daemon, id string) *ecdsa.PrivateKey {
	t.Helper()
	pk, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	raw, _ := pk.PublicKey.ECDH()
	d.mu.Lock()
	if err := d.store.PutDevice(state.Device{ID: id, Name: "Test iPhone", Platform: "ios", PublicKey: []byte{1}, Paired: time.Now(), LastSeen: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := d.hammockKey.setApprovalKey(&conn{deviceID: id}, &pb.SetApprovalKey{PublicKey: raw.Bytes()}); err != nil {
		t.Fatal(err)
	}
	d.mu.Unlock()
	return pk
}

func agentConn(t *testing.T, d *Daemon) agent.ExtendedAgent {
	t.Helper()
	c, err := net.Dial("unix", SSHAgentSocketPath(d.cfg.Dir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return agent.NewClient(c)
}

func hammockAgentKey(t *testing.T, ag agent.ExtendedAgent) *agent.Key {
	t.Helper()
	keys, err := ag.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if strings.HasPrefix(k.Comment, "Hammock-Key") {
			return k
		}
	}
	t.Fatalf("no Hammock Key in %v", keys)
	return nil
}

func waitKeyRequest(t *testing.T, d *Daemon) *pb.HammockKeyRequest {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		d.mu.Lock()
		for _, r := range d.hammockKey.reqs {
			req := r.req
			d.mu.Unlock()
			return req
		}
		d.mu.Unlock()
	}
	t.Fatal("no Hammock Key request")
	return nil
}

// Creating the key lets the phones waiting to approve do so; panes' agent
// lists it; a phone's approval (its signature over the request) gets a
// signature that checks out, and the Touch ID prompt here is withdrawn.
func TestHammockKeyPhoneApproval(t *testing.T) {
	sshConfig(t, "ssh-agent-forwarding = true\n")
	useFakeKeyHelper(t, "wait")
	d := startDaemon(t, shortDir(t))
	phone := addPhone(t, d, "dv_phone")
	if st := keyStatus(t, d, pb.HammockKeyCommand_OP_STATUS, ""); st.Exists || len(st.CanAdd) != 1 {
		t.Fatalf("before: %v", st)
	}
	// Creating asks with Touch ID: allow that one.
	t.Setenv("HMK_TEST_TOUCH", "allow")
	st := keyStatus(t, d, pb.HammockKeyCommand_OP_CREATE, "")
	if !st.Exists || len(st.Approvers) != 1 || st.Approvers[0].DeviceId != "dv_phone" || len(st.CanAdd) != 0 {
		t.Fatalf("after create: %v", st)
	}
	if b, err := os.ReadFile(st.PublicKeyPath); err != nil || !strings.HasPrefix(string(b), "ecdsa-sha2-nistp256 ") {
		t.Fatalf("pub file: %q %v", b, err)
	}
	t.Setenv("HMK_TEST_TOUCH", "wait")

	ag := agentConn(t, d)
	k := hammockAgentKey(t, ag)
	pub, _ := ssh.ParsePublicKey(k.Blob)
	data := []byte("SSHSIG\x00\x00\x00\x03git-whatever")
	type result struct {
		sig *ssh.Signature
		err error
	}
	done := make(chan result, 1)
	go func() {
		sig, err := ag.Sign(pub, data)
		done <- result{sig, err}
	}()
	req := waitKeyRequest(t, d)
	if req.What != "Sign for git (a commit or tag)" || req.WindowMs != 0 {
		t.Fatalf("request: %v", req)
	}
	expires := time.Now().Add(time.Minute).UnixMilli()
	h := sha256.Sum256(approvalMessage(req.KeyId, req.Id, req.DataHash, "once", req.PaneId, expires))
	asn, _ := ecdsa.SignASN1(rand.Reader, phone, h[:])
	// Someone else's phone can't: its signature doesn't check out.
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	h2 := sha256.Sum256(approvalMessage(req.KeyId, req.Id, req.DataHash, "once", req.PaneId, expires))
	bad, _ := ecdsa.SignASN1(rand.Reader, other, h2[:])
	if req.KeyId == "" {
		t.Fatal("request names no key")
	}
	verdict := make(chan error, 1)
	reply := func(err error) { verdict <- err }
	d.mu.Lock()
	err := d.hammockKey.respond(&conn{deviceID: "dv_phone"}, &pb.RespondHammockKey{Id: req.Id, Allow: true, Signature: bad, ExpiresUnixMs: expires}, reply)
	d.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	// The phone hears it didn't take.
	if err := <-verdict; err == nil {
		t.Fatal("a forged approval was taken")
	}
	select {
	case r := <-done:
		t.Fatalf("signed with a bad approval: %v %v", r.sig, r.err)
	default:
	}
	d.mu.Lock()
	err = d.hammockKey.respond(&conn{deviceID: "dv_phone"}, &pb.RespondHammockKey{Id: req.Id, Allow: true, Signature: asn, ExpiresUnixMs: expires}, reply)
	d.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := <-verdict; err != nil {
		t.Fatal(err)
	}
	var r result
	select {
	case r = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("no signature")
	}
	if r.err != nil {
		t.Fatal(r.err)
	}
	if err := pub.Verify(data, r.sig); err != nil {
		t.Fatalf("signature doesn't verify: %v", err)
	}
	d.mu.Lock()
	left := len(d.hammockKey.reqs)
	d.mu.Unlock()
	if left != 0 {
		t.Fatal("request still pending")
	}
}

// Touch ID here: "Don't Allow" refuses; an approval of a person's own
// program opens a window its pane's next signature uses without asking.
func TestHammockKeyTouchID(t *testing.T) {
	sshConfig(t, "ssh-agent-forwarding = true\n")
	useFakeKeyHelper(t, "allow")
	d := startDaemon(t, shortDir(t))
	keyStatus(t, d, pb.HammockKeyCommand_OP_CREATE, "")
	ag := agentConn(t, d)
	pub, _ := ssh.ParsePublicKey(hammockAgentKey(t, ag).Blob)
	data := []byte("hello")
	sig, err := ag.Sign(pub, data)
	if err != nil {
		t.Fatal(err)
	}
	if err := pub.Verify(data, sig); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HMK_TEST_TOUCH", "deny")
	if _, err := ag.Sign(pub, data); err == nil {
		t.Fatal("signed though you said no")
	}

	// Touch ID for a pane's own program opens a window: the next one in
	// that pane goes through the token, Touch ID not asked again.
	t.Setenv("HMK_TEST_TOUCH", "allow")
	if _, err := d.hammockKey.sign("pn_x", false, 0, data); err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	w, ok := d.hammockKey.windows[windowKey{"pn_x", false}]
	d.mu.Unlock()
	if !ok || w.token != "tok:pn_x" {
		t.Fatalf("no window: %+v", w)
	}
	t.Setenv("HMK_TEST_TOUCH", "deny")
	if _, err := d.hammockKey.sign("pn_x", false, 0, data); err != nil {
		t.Fatalf("window: %v", err)
	}
	// Another pane has none.
	if _, err := d.hammockKey.sign("pn_y", false, 0, data); err == nil {
		t.Fatal("signed in another pane without asking")
	}
	// An expired window asks again.
	d.mu.Lock()
	d.hammockKey.windows[windowKey{"pn_x", false}] = keyWindow{token: "tok:pn_x", until: time.Now().Add(-time.Second)}
	d.mu.Unlock()
	if _, err := d.hammockKey.sign("pn_x", false, 0, data); err == nil {
		t.Fatal("an expired window signed")
	}
	// Your window isn't an agent's.
	d.mu.Lock()
	d.hammockKey.windows[windowKey{"pn_x", false}] = keyWindow{token: "tok:pn_x", until: time.Now().Add(time.Minute)}
	d.mu.Unlock()
	if _, err := d.hammockKey.sign("pn_x", true, 0, data); err == nil {
		t.Fatal("an agent signed within your window")
	}

	// An agent's request allowed without its box ticked opens no window.
	t.Setenv("HMK_TEST_TOUCH", "allow")
	if _, err := d.hammockKey.sign("pn_z", true, 0, data); err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	_, ok = d.hammockKey.windows[windowKey{"pn_z", true}]
	d.mu.Unlock()
	if ok {
		t.Fatal("an agent's window opened without the box")
	}
	// With it ticked: 5 minutes, the agent's own.
	t.Setenv("HMK_TEST_TOUCH", "allow-window")
	if _, err := d.hammockKey.sign("pn_z", true, 0, data); err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	w, ok = d.hammockKey.windows[windowKey{"pn_z", true}]
	d.mu.Unlock()
	if left := time.Until(w.until); !ok || w.token != "tok:pn_z:agent" || left > 5*time.Minute || left < 4*time.Minute {
		t.Fatalf("agent's window: %+v", w)
	}
	t.Setenv("HMK_TEST_TOUCH", "deny")
	if _, err := d.hammockKey.sign("pn_z", true, 0, data); err != nil {
		t.Fatalf("agent's window: %v", err)
	}
	// It isn't yours.
	if _, err := d.hammockKey.sign("pn_z", false, 0, data); err == nil {
		t.Fatal("your program signed within the agent's window")
	}
	// Yours, opened in the same pane, sits beside it: neither replaces the other.
	t.Setenv("HMK_TEST_TOUCH", "allow")
	if _, err := d.hammockKey.sign("pn_z", false, 0, data); err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	mine, okMine := d.hammockKey.windows[windowKey{"pn_z", false}]
	its, okIts := d.hammockKey.windows[windowKey{"pn_z", true}]
	d.mu.Unlock()
	if !okMine || !okIts || mine.token != "tok:pn_z" || its.token != "tok:pn_z:agent" {
		t.Fatalf("windows side by side: %+v %+v", mine, its)
	}
	// From outside Hammock: no window, however it's allowed.
	t.Setenv("HMK_TEST_TOUCH", "allow-window")
	if _, err := d.hammockKey.sign(outsidePane, true, 0, data); err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	_, ok = d.hammockKey.windows[windowKey{outsidePane, true}]
	d.mu.Unlock()
	if ok {
		t.Fatal("a window for outside Hammock")
	}

	// Nobody to ask (Touch ID can't, no phone may approve): it says so at
	// once rather than keeping ssh waiting.
	t.Setenv("HMK_TEST_TOUCH", "unavailable")
	start := time.Now()
	if _, err := d.hammockKey.sign("", false, 0, data); err == nil || time.Since(start) > 10*time.Second {
		t.Fatalf("%v after %v", err, time.Since(start))
	}
}

// hammock-key says where panes' agent offers the Hammock Key: after your own
// agent's keys (unset), before them (first), or not at all (off: the key is
// kept, but neither listed nor signed with).
func TestHammockKeyUse(t *testing.T) {
	sshConfig(t, "")
	useFakeKeyHelper(t, "allow")
	// At this Mac, whatever the one running the tests is doing: away, the
	// Hammock Key is listed first whatever hammock-key says.
	oldLocked, oldIdle := screenLocked, idleTime
	t.Cleanup(func() { screenLocked, idleTime = oldLocked, oldIdle })
	screenLocked = func() bool { return false }
	idleTime = func() time.Duration { return 0 }
	d := startDaemon(t, shortDir(t))
	keyStatus(t, d, pb.HammockKeyCommand_OP_CREATE, "")
	_, own, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ring := agent.NewKeyring()
	if err := ring.Add(agent.AddedKey{PrivateKey: own, Comment: "own"}); err != nil {
		t.Fatal(err)
	}
	conn := &sshAgentConn{h: d.sshHub, own: ring.(agent.ExtendedAgent), remote: map[string]remoteKey{}}
	order := func() string {
		t.Helper()
		keys, err := conn.List()
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, k := range keys {
			names = append(names, strings.SplitN(k.Comment, "-", 2)[0])
		}
		return strings.Join(names, ",")
	}
	use := func(v string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(os.Getenv("HMK_CONFIG_DIR"), "config"), []byte("hammock-key = "+v+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if got := order(); got != "own,Hammock" {
		t.Fatalf("unset: %s", got)
	}
	use("first")
	if got := order(); got != "Hammock,own" {
		t.Fatalf("first: %s", got)
	}
	use("off")
	if got := order(); got != "own" {
		t.Fatalf("off: %s", got)
	}
	pub, _ := ssh.ParsePublicKey(d.hammockKey.agentKey().blob)
	if _, err := conn.Sign(pub, []byte("hello")); err == nil {
		t.Fatal("signed with the Hammock Key while it's off")
	}
	if !keyStatus(t, d, pb.HammockKeyCommand_OP_STATUS, "").Exists {
		t.Fatal("turning it off deleted the key")
	}
}

func TestRedactURLs(t *testing.T) {
	if got := redactURLs("git push https://sam:ghp_secret@github.com/x/y main"); got != "git push https://github.com/x/y main" {
		t.Fatal(got)
	}
	if got := redactURLs("ssh git@github.com"); got != "ssh git@github.com" {
		t.Fatal(got)
	}
}

// A phone may approve an agent's request for a while: 5 minutes, the
// agent's window, not yours.
func TestHammockKeyPhoneAgentWindow(t *testing.T) {
	sshConfig(t, "ssh-agent-forwarding = true\n")
	useFakeKeyHelper(t, "wait")
	d := startDaemon(t, shortDir(t))
	phone := addPhone(t, d, "dv_phone")
	t.Setenv("HMK_TEST_TOUCH", "allow")
	keyStatus(t, d, pb.HammockKeyCommand_OP_CREATE, "")
	t.Setenv("HMK_TEST_TOUCH", "wait")
	data := []byte("hello")
	done := make(chan error, 1)
	go func() {
		_, err := d.hammockKey.sign("pn_a", true, 0, data)
		done <- err
	}()
	req := waitKeyRequest(t, d)
	if !req.Agent || req.WindowMs != hammockKeyAgentWindow.Milliseconds() {
		t.Fatalf("request: %v", req)
	}
	expires := time.Now().Add(time.Minute).UnixMilli()
	h := sha256.Sum256(approvalMessage(req.KeyId, req.Id, req.DataHash, "window", req.PaneId, expires))
	asn, _ := ecdsa.SignASN1(rand.Reader, phone, h[:])
	verdict := make(chan error, 1)
	d.mu.Lock()
	err := d.hammockKey.respond(&conn{deviceID: "dv_phone"}, &pb.RespondHammockKey{Id: req.Id, Allow: true, Window: true, Signature: asn, ExpiresUnixMs: expires},
		func(err error) { verdict <- err })
	d.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := <-verdict; err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	w, ok := d.hammockKey.windows[windowKey{"pn_a", true}]
	_, yours := d.hammockKey.windows[windowKey{"pn_a", false}]
	d.mu.Unlock()
	if !ok || w.token != "tok:pn_a:agent" || yours {
		t.Fatalf("windows: %+v %v", w, yours)
	}
}

// Agents can't approve, nor create or delete the key; a phone can't
// approve for a while what offers no window (a request from outside
// Hammock's panes).
func TestHammockKeyAgentsAndScope(t *testing.T) {
	sshConfig(t, "ssh-agent-forwarding = true\n")
	useFakeKeyHelper(t, "allow")
	d := startDaemon(t, shortDir(t))
	keyStatus(t, d, pb.HammockKeyCommand_OP_CREATE, "")
	c := &conn{d: d, caller: &caller{pane: "pn_agent", agent: true}}
	for _, m := range []*pb.ClientMessage{
		{Msg: &pb.ClientMessage_HammockKeyCommand{HammockKeyCommand: &pb.HammockKeyCommand{Op: pb.HammockKeyCommand_OP_DELETE}}},
		{Msg: &pb.ClientMessage_RespondHammockKey{RespondHammockKey: &pb.RespondHammockKey{Id: "fk_x", Allow: true}}},
		{Msg: &pb.ClientMessage_SshSetup{SshSetup: &pb.SshSetup{Apply: true}}},
	} {
		if err := c.agentCheck(m); err == nil {
			t.Fatalf("an agent may send %T", m.Msg)
		}
	}
	d.mu.Lock()
	d.hammockKey.reqs["fk_a"] = &keyReq{req: &pb.HammockKeyRequest{Id: "fk_a", Agent: true}, done: make(chan keyResult, 1), cancel: func() {}}
	err := d.hammockKey.respond(&conn{deviceID: "dv"}, &pb.RespondHammockKey{Id: "fk_a", Allow: true, Window: true, Signature: []byte{1}}, func(error) {})
	if err == nil {
		t.Fatal("approved for a while a request that offers none")
	}
	// Approving needs a phone's signature: a client here can only deny.
	if err := d.hammockKey.respond(&conn{}, &pb.RespondHammockKey{Id: "fk_a", Allow: true}, func(error) {}); err == nil {
		t.Fatal("approved from a client without Touch ID or a phone")
	}
	delete(d.hammockKey.reqs, "fk_a")
	d.mu.Unlock()
}

// Away from the Mac, the Hammock Key comes first and an agent that asks you
// (1Password) isn't offered; here, it's last.
func TestHammockKeyListOrder(t *testing.T) {
	sshConfig(t, "ssh-agent-forwarding = true\n")
	useFakeKeyHelper(t, "allow")
	d := startDaemon(t, shortDir(t))
	keyStatus(t, d, pb.HammockKeyCommand_OP_CREATE, "")
	sock, _ := testAgent(t, "own-key")
	d.mu.Lock()
	d.sshHub.own = sock
	d.mu.Unlock()
	oldLocked, oldIdle := screenLocked, idleTime
	t.Cleanup(func() { screenLocked, idleTime = oldLocked, oldIdle })
	idleTime = func() time.Duration { return 0 }

	screenLocked = func() bool { return false }
	keys, _ := agentConn(t, d).List()
	if len(keys) != 2 || keys[0].Comment != "own-key" || !strings.HasPrefix(keys[1].Comment, "Hammock-Key") {
		t.Fatalf("here: %v", keys)
	}
	screenLocked = func() bool { return true }
	keys, _ = agentConn(t, d).List()
	if len(keys) != 2 || !strings.HasPrefix(keys[0].Comment, "Hammock-Key") || keys[1].Comment != "own-key" {
		t.Fatalf("away: %v", keys)
	}
	// An agent that asks you, while you're away: left out.
	link := filepath.Join(shortDir(t), "com.1password.sock")
	if err := os.Symlink(sock, link); err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	d.sshHub.own = link
	d.mu.Unlock()
	keys, _ = agentConn(t, d).List()
	if len(keys) != 1 || !strings.HasPrefix(keys[0].Comment, "Hammock-Key") {
		t.Fatalf("away, 1Password: %v", keys)
	}
	// At the Mac, untouched for a few minutes (reading what an agent does):
	// 1Password's keys are still offered first.
	screenLocked = func() bool { return false }
	idleTime = func() time.Duration { return 3 * time.Minute }
	keys, _ = agentConn(t, d).List()
	if len(keys) != 2 || keys[0].Comment != "own-key" {
		t.Fatalf("idle a little, 1Password: %v", keys)
	}
	// You've used Hammock on your phone since you last touched the Mac: away,
	// though its screen's on.
	d.mu.Lock()
	d.phoneUsed()
	d.mu.Unlock()
	keys, _ = agentConn(t, d).List()
	if len(keys) != 1 || !strings.HasPrefix(keys[0].Comment, "Hammock-Key") {
		t.Fatalf("on the phone, 1Password: %v", keys)
	}
	// Then the Mac again: here.
	idleTime = func() time.Duration { return 0 }
	keys, _ = agentConn(t, d).List()
	if len(keys) != 2 || keys[0].Comment != "own-key" {
		t.Fatalf("back at the Mac: %v", keys)
	}
	// Left a good while: away.
	idleTime = func() time.Duration { return sshAwayIdle }
	d.mu.Lock()
	d.phoneAt = time.Time{}
	d.mu.Unlock()
	keys, _ = agentConn(t, d).List()
	if len(keys) != 1 {
		t.Fatalf("left a while, 1Password: %v", keys)
	}
}

func TestDescribeSigning(t *testing.T) {
	login := ssh.Marshal(struct {
		Session []byte
		Type    byte
		User    string
		Service string
	}{[]byte("sid"), 50, "git", "ssh-connection"})
	if what, _ := describeSigning(login, 0); what != "Log in as git" {
		t.Fatal(what)
	}
	sig := append([]byte("SSHSIG"), ssh.Marshal(struct{ NS string }{"file"})...)
	if what, _ := describeSigning(sig, 0); what != "Sign a file" {
		t.Fatal(what)
	}
	if what, _ := describeSigning([]byte("x"), 0); what != "Sign with your Hammock Key" {
		t.Fatal(what)
	}
	if cmd := callerCommand(os.Getpid()); cmd == "" {
		t.Fatal("no command for this process")
	}
}

func TestSSHConfigSetup(t *testing.T) {
	cfg := `# Added by OrbStack: 'orb' SSH host for Linux machines
# This only works if it's at the top of ssh_config (before any Host blocks).
Include ~/.orbstack/ssh/config

Host *
  SendEnv ITERM_PROFILE
  IdentityAgent "~/Library/Group Containers/2BUA8C4S2C.com.1password/t/agent.sock"

Host 10.10.10.10
    User root
`
	s := parseSSHConfig(cfg)
	if !strings.HasSuffix(s.agent, "2BUA8C4S2C.com.1password/t/agent.sock") || s.routed {
		t.Fatalf("scan: %+v", s)
	}
	if name, asks := sshAgentName(s.agent); name != "1Password" || !asks {
		t.Fatal(name, asks)
	}
	out := insertSSHBlock(cfg, sshBlock(s.agent))
	i, j, k := strings.Index(out, "Match exec"), strings.Index(out, "Match all"), strings.Index(out, "Include ~/.orbstack")
	if i != strings.Index(out, "Match") || j < i || k < j {
		t.Fatalf("block in the wrong place:\n%s", out)
	}
	if !parseSSHConfig(out).routed {
		t.Fatal("not routed after")
	}
	// An IdentityAgent before any Host line, and a block after it: ssh
	// takes the first, so that's not routed; inserting puts it first.
	top := "IdentityAgent ~/.1password/agent.sock\nHost *\n  User x\n"
	if s := parseSSHConfig(top); s.agent == "" || s.routed {
		t.Fatalf("%+v", s)
	}
	if parseSSHConfig(top + sshBlock("")).routed {
		t.Fatal("a block after the agent counts as routed")
	}
	if !parseSSHConfig(insertSSHBlock(top, sshBlock(""))).routed {
		t.Fatal("not routed after inserting")
	}
	// Host-specific agents don't count; nor does SSH_AUTH_SOCK.
	if a := parseSSHConfig("Host work\n  IdentityAgent /x.sock\nHost *\n  IdentityAgent SSH_AUTH_SOCK\n").agent; a != "" {
		t.Fatal(a)
	}

	// Applying writes the block and keeps the old file.
	dir := t.TempDir()
	path := filepath.Join(dir, "config")
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	old := sshConfigPath
	sshConfigPath = func() string { return path }
	t.Cleanup(func() { sshConfigPath = old })
	sshConfig(t, "ssh-agent-forwarding = true\n")
	d := startDaemon(t, shortDir(t))
	r, err := d.sshSetup(&pb.SshSetup{})
	if err != nil || r.Routed || r.AgentName != "1Password" {
		t.Fatalf("%v %v", r, err)
	}
	r, err = d.sshSetup(&pb.SshSetup{Apply: true})
	if err != nil || !r.Applied {
		t.Fatalf("%v %v", r, err)
	}
	b, _ := os.ReadFile(path)
	if !bytes.Contains(b, []byte(`Match exec "test -n \"$HMK_PANE_ID\""`)) {
		t.Fatalf("%s", b)
	}
	if bk, _ := os.ReadFile(r.BackupPath); string(bk) != cfg {
		t.Fatal("backup differs")
	}
	if r, _ := d.sshSetup(&pb.SshSetup{Apply: true}); r.Applied {
		t.Fatal("applied twice")
	}
	// Hammock's agent passes requests on to 1Password's.
	if up := d.sshHub.upstream(); !strings.HasSuffix(up, "com.1password/t/agent.sock") {
		t.Fatal(up)
	}
}

// A request goes to your phones only once you're away from the Mac: at it,
// its Touch ID prompt is enough.
func TestHammockKeyPushWhenAway(t *testing.T) {
	sshConfig(t, "ssh-agent-forwarding = true\n")
	useFakeKeyHelper(t, "allow")
	var idle atomic.Int64
	var locked atomic.Bool
	oldIdle, oldLocked, oldPoll := idleTime, screenLocked, pushPoll
	idleTime = func() time.Duration { return time.Duration(idle.Load()) }
	screenLocked, pushPoll = locked.Load, 20*time.Millisecond
	var pushes atomic.Int32
	pushed = func(event, _ string) {
		if event == "hammock_key" {
			pushes.Add(1)
		}
	}
	t.Cleanup(func() { idleTime, screenLocked, pushPoll, pushed = oldIdle, oldLocked, oldPoll, nil })

	d := startDaemon(t, shortDir(t))
	addPhone(t, d, "dv_phone")
	keyStatus(t, d, pb.HammockKeyCommand_OP_CREATE, "")
	t.Setenv("HMK_TEST_TOUCH", "wait")

	ag := agentConn(t, d)
	pub, _ := ssh.ParsePublicKey(hammockAgentKey(t, ag).Blob)
	done := make(chan error, 1)
	go func() { _, err := ag.Sign(pub, []byte("SSHSIG\x00\x00\x00\x03git-x")); done <- err }()
	req := waitKeyRequest(t, d)
	time.Sleep(200 * time.Millisecond)
	if n := pushes.Load(); n != 0 {
		t.Fatalf("pushed %d times while you're at the Mac", n)
	}
	locked.Store(true) // you've gone
	for deadline := time.Now().Add(5 * time.Second); pushes.Load() == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not pushed once you'd gone")
		}
	}
	d.mu.Lock()
	_ = d.hammockKey.respond(&conn{}, &pb.RespondHammockKey{Id: req.Id}, func(error) {})
	d.mu.Unlock()
	if err := <-done; err == nil {
		t.Fatal("signed after a no")
	}
	if n := pushes.Load(); n != 1 {
		t.Fatalf("pushed %d times", n)
	}
}

// A request is pushed to an iPhone showing a pane, but not to a phone that
// says Hammock's in front: that asks in the app.
func TestHammockKeyPushToAPhoneInUse(t *testing.T) {
	useFakeKeyHelper(t, "allow")
	pushes := 0
	pushed = func(event, _ string) {
		if event == "hammock_key" {
			pushes++
		}
	}
	t.Cleanup(func() { pushed = nil })
	d := startDaemon(t, shortDir(t))
	addPhone(t, d, "dv_phone")
	keyStatus(t, d, pb.HammockKeyCommand_OP_CREATE, "")

	d.mu.Lock()
	defer d.mu.Unlock()
	c := &conn{d: d, deviceID: "dv_phone"}
	d.conns[c] = struct{}{}
	defer delete(d.conns, c)
	for _, x := range []struct {
		name string
		at   *pb.Presence
		want int
	}{
		{"an iPhone showing a pane", &pb.Presence{OnScreen: true, VisiblePaneIds: []string{"pn_1"}}, 1},
		{"in front", &pb.Presence{Foreground: true, VisiblePaneIds: []string{"pn_1"}}, 0},
	} {
		pushes, c.presence = 0, x.at
		d.hammockKey.pushRequest(&keyReq{req: &pb.HammockKeyRequest{Id: "kr_1"}})
		if pushes != x.want {
			t.Errorf("%s: pushed %d times, want %d", x.name, pushes, x.want)
		}
	}
}

// The helper's panel gets where a request is from as its own fields:
// the Group (and its emoji), the tab, the agent asking, the command.
func TestHammockKeyPrompt(t *testing.T) {
	d := &Daemon{panes: map[string]*pane{}, tabs: map[string]*pb.Tab{}, groups: map[string]*pb.Group{}, people: map[string]*pb.Person{}}
	d.groups["gp_1"] = &pb.Group{Id: "gp_1", Name: "Web", Icon: "🌴", TabIds: []string{"tb_1"}}
	d.tabs["tb_1"] = &pb.Tab{Id: "tb_1", GroupId: "gp_1", Name: "api", Layout: leaf("pn_1")}
	d.panes["pn_1"] = newPane(d, &pb.Pane{Id: "pn_1", TabId: "tb_1", Agent: &pb.Agent{Harness: "claude"}})

	p, id := d.keyPrompt("pn_1", true, "git push")
	want := map[string]any{"group": "Web", "group_icon": "🌴", "tab": "api", "agent": "Claude", "command": "git push"}
	if id != "gp_1" || len(p) != len(want) {
		t.Fatalf("%q %v", id, p)
	}
	for k, v := range want {
		if p[k] != v {
			t.Errorf("%s: %v, want %v", k, p[k], v)
		}
	}
	// A person's own program: no agent.
	if p, _ := d.keyPrompt("pn_1", false, ""); p["agent"] != nil {
		t.Errorf("agent for a program: %v", p["agent"])
	}
	// Nowhere (a program outside Hammock's panes).
	if p, id := d.keyPrompt("", false, "ssh"); id != "" || p["group"] != "" || p["tab"] != "" {
		t.Errorf("%q %v", id, p)
	}
	if got := d.tabPath("pn_1"); got != "Web ▸ api" {
		t.Errorf("tabPath %q", got)
	}
}

// A prompt sent from the phone's agent view (not raw typing) counts as using
// the phone, so signing then goes to the Hammock Key, not 1Password.
func TestPhoneActionAgentView(t *testing.T) {
	for _, m := range []*pb.ClientMessage{
		{Msg: &pb.ClientMessage_AgentSend{AgentSend: &pb.AgentSend{}}},
		{Msg: &pb.ClientMessage_AgentAnswer{AgentAnswer: &pb.AgentAnswer{}}},
		{Msg: &pb.ClientMessage_StartAgent{StartAgent: &pb.StartAgent{}}},
	} {
		if !phoneAction(m) {
			t.Errorf("%T isn't a phone action", m.Msg)
		}
	}
	if phoneAction(&pb.ClientMessage{Msg: &pb.ClientMessage_WatchAgent{WatchAgent: &pb.WatchAgent{}}}) {
		t.Error("watching an agent (sent on reconnect) counts as using the phone")
	}
}

// loginData is what an SSH login as user signs (RFC 4252).
func loginData(user string) []byte {
	str := func(s string) []byte { return append(binary.BigEndian.AppendUint32(nil, uint32(len(s))), s...) }
	b := append(str("session-id"), 50)
	b = append(b, str(user)...)
	return append(b, str("ssh-connection")...)
}

// A rule: a phone approves an agent's login as git and allows it for the
// Group for a while; the next signs without asking, for that kind, that
// Group and agents only; ending it asks again. Touch ID here can make one
// too, and none lasts more than a day.
func TestHammockKeyRules(t *testing.T) {
	sshConfig(t, "ssh-agent-forwarding = true\n")
	useFakeKeyHelper(t, "wait")
	d := startDaemon(t, shortDir(t))
	phone := addPhone(t, d, "dv_phone")
	t.Setenv("HMK_TEST_TOUCH", "allow")
	keyStatus(t, d, pb.HammockKeyCommand_OP_CREATE, "")
	d.mu.Lock()
	for _, g := range []string{"1", "2"} {
		d.groups["gp_"+g] = &pb.Group{Id: "gp_" + g, Name: "Web " + g, TabIds: []string{"tb_" + g}}
		d.tabs["tb_"+g] = &pb.Tab{Id: "tb_" + g, GroupId: "gp_" + g, Name: "api", Layout: leaf("pn_" + g)}
		d.panes["pn_"+g] = newPane(d, &pb.Pane{Id: "pn_" + g, TabId: "tb_" + g})
	}
	d.mu.Unlock()
	git := loginData("git")

	// approve answers the request waiting, from the phone, making a rule
	// until then (0: until you end it).
	approve := func(until int64) error {
		t.Helper()
		req := waitKeyRequest(t, d)
		expires := time.Now().Add(time.Minute).UnixMilli()
		h := sha256.Sum256(ruleApprovalMessage(req.KeyId, req.Id, req.DataHash, req.PaneId, expires, req.GroupId, until))
		asn, _ := ecdsa.SignASN1(rand.Reader, phone, h[:])
		verdict := make(chan error, 1)
		d.mu.Lock()
		err := d.hammockKey.respond(&conn{deviceID: "dv_phone"}, &pb.RespondHammockKey{Id: req.Id, Allow: true, Signature: asn,
			ExpiresUnixMs: expires, RuleUntilUnixMs: until, RuleAlways: until == 0}, func(err error) { verdict <- err })
		d.mu.Unlock()
		if err != nil {
			return err
		}
		return <-verdict
	}
	sign := func(pane string, agent bool, data []byte) chan error {
		done := make(chan error, 1)
		go func() { _, err := d.hammockKey.sign(pane, agent, 0, data); done <- err }()
		return done
	}

	t.Setenv("HMK_TEST_TOUCH", "wait")
	done := sign("pn_1", true, git)
	req := waitKeyRequest(t, d)
	if req.GroupId != "gp_1" || req.GroupName != "Web 1" || req.RuleWhat != "SSH logins as git" {
		t.Fatalf("request: %v", req)
	}
	// More than a day: refused.
	if err := approve(time.Now().Add(25 * time.Hour).UnixMilli()); err == nil {
		t.Fatal("a rule for more than a day")
	}
	if err := approve(time.Now().Add(8 * time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	st := proto.CloneOf(d.hammockKey.status)
	d.mu.Unlock()
	if len(st.Rules) != 1 || st.Rules[0].GroupName != "Web 1" || !st.Rules[0].Agent || st.Rules[0].What != "SSH logins as git" || st.Rules[0].By != "Test iPhone" {
		t.Fatalf("rules: %v", st.Rules)
	}

	// Covered: no asking (Touch ID would say no).
	t.Setenv("HMK_TEST_TOUCH", "deny")
	if err := <-sign("pn_1", true, git); err != nil {
		t.Fatalf("under the rule: %v", err)
	}
	// Not covered: your own programs, another user, git signing, another Group.
	for _, c := range []struct {
		pane  string
		agent bool
		data  []byte
	}{{"pn_1", false, git}, {"pn_1", true, loginData("root")}, {"pn_1", true, []byte("SSHSIG\x00\x00\x00\x03git")}, {"pn_2", true, git}} {
		if err := <-sign(c.pane, c.agent, c.data); err == nil {
			t.Fatalf("signed without asking: %+v", c)
		}
	}
	// A rule the helper doesn't have (ended there) asks, and goes.
	d.mu.Lock()
	d.hammockKey.rules = append(d.hammockKey.rules, keyRule{id: "kr_gone", group: "gp_2", agent: true, kind: "login:git", until: time.Now().Add(time.Hour).UnixMilli()})
	d.mu.Unlock()
	if err := <-sign("pn_2", true, git); err == nil {
		t.Fatal("signed by a rule the helper doesn't have")
	}
	d.mu.Lock()
	_, stale := d.hammockKey.rule("pn_2", true, git)
	d.mu.Unlock()
	if stale {
		t.Fatal("the stale rule stayed")
	}

	// Ending it: asked again.
	st = keyStatusRule(t, d, st.Rules[0].Id)
	if len(st.Rules) != 0 {
		t.Fatalf("after ending: %v", st.Rules)
	}
	if err := <-sign("pn_1", true, git); err == nil {
		t.Fatal("signed after the rule ended")
	}

	// Until you end it: for git's logins, not a server's.
	t.Setenv("HMK_TEST_TOUCH", "wait")
	done = sign("pn_1", true, loginData("root"))
	if req := waitKeyRequest(t, d); req.RuleCanAlways {
		t.Fatalf("always offered for a login as root: %v", req)
	}
	if err := approve(0); err == nil {
		t.Fatal("a rule until you end it, for a login as root")
	}
	d.mu.Lock()
	for id := range d.hammockKey.reqs {
		d.mu.Unlock()
		d.hammockKey.finish(id, keyResult{err: errKeyDeclined})
		d.mu.Lock()
	}
	d.mu.Unlock()
	<-done
	done = sign("pn_1", true, git)
	if req := waitKeyRequest(t, d); !req.RuleCanAlways {
		t.Fatalf("always not offered for git: %v", req)
	}
	if err := approve(0); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	t.Setenv("HMK_TEST_TOUCH", "deny")
	if err := <-sign("pn_1", true, git); err != nil {
		t.Fatalf("under the rule until you end it: %v", err)
	}
	d.mu.Lock()
	st = proto.CloneOf(d.hammockKey.status)
	d.mu.Unlock()
	if len(st.Rules) != 1 || st.Rules[0].UntilUnixMs != 0 {
		t.Fatalf("rules: %v", st.Rules)
	}
	keyStatusRule(t, d, st.Rules[0].Id)

	// Touch ID here makes one too.
	t.Setenv("HMK_TEST_TOUCH", "allow-rule")
	if err := <-sign("pn_2", false, git); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HMK_TEST_TOUCH", "deny")
	if err := <-sign("pn_2", false, git); err != nil {
		t.Fatalf("under the rule made here: %v", err)
	}

	// Someone else who can type in the Group (a Drive member) turns its
	// rules off, and none is offered there.
	d.mu.Lock()
	d.groups["gp_2"].Members = []*pb.Member{{UserId: "us_guest", Role: pb.Role_ROLE_DRIVER}}
	d.mu.Unlock()
	if err := <-sign("pn_2", false, git); err == nil {
		t.Fatal("a rule signed in a Group a guest can type in")
	}
	t.Setenv("HMK_TEST_TOUCH", "wait")
	done = sign("pn_2", false, git)
	if req := waitKeyRequest(t, d); req.RuleWhat != "" {
		t.Fatalf("a rule offered in a Group a guest can type in: %v", req)
	}
	d.mu.Lock()
	for id := range d.hammockKey.reqs {
		d.mu.Unlock()
		d.hammockKey.finish(id, keyResult{err: errKeyDeclined})
		d.mu.Lock()
	}
	d.groups["gp_2"].Members = nil
	d.mu.Unlock()
	<-done

	// A phone's rule the helper made as the request was answered here: audited all the same.
	d.hammockKey.finish("fk_gone", keyResult{rule: "kr_late", by: "Test iPhone"})
	d.mu.Lock()
	evs, _ := d.store.RecentAudit(20)
	d.mu.Unlock()
	if !slices.ContainsFunc(evs, func(e state.AuditEvent) bool {
		return e.Action == "hmk-key-rule" && strings.Contains(e.Detail, "Test iPhone")
	}) {
		t.Fatal("a rule made late wasn't audited")
	}

	// A request no rule can cover (outside a Group) can't be approved with one.
	t.Setenv("HMK_TEST_TOUCH", "wait")
	done = sign("pn_none", true, git)
	if req := waitKeyRequest(t, d); req.RuleWhat != "" {
		t.Fatalf("a rule offered outside a Group: %v", req)
	}
	if err := approve(time.Now().Add(time.Hour).UnixMilli()); err == nil {
		t.Fatal("a rule for a request outside a Group")
	}
	d.mu.Lock()
	for id := range d.hammockKey.reqs {
		d.mu.Unlock()
		d.hammockKey.finish(id, keyResult{err: errKeyDeclined})
		d.mu.Lock()
	}
	d.mu.Unlock()
	<-done
}

func keyStatusRule(t *testing.T, d *Daemon, id string) *pb.HammockKeyStatus {
	t.Helper()
	st, err := d.hammockKey.command(&pb.HammockKeyCommand{Op: pb.HammockKeyCommand_OP_REMOVE_RULE, RuleId: id})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestRuleKind(t *testing.T) {
	for data, want := range map[string]string{
		string(loginData("git")):                   "login:git",
		string(loginData("ro\not\u00e9")):          "",
		"SSHSIG\x00\x00\x00\x03git":                "sign:git",
		"hello":                                    "",
		string(loginData(strings.Repeat("a", 50))): "",
		string(loginData("")):                      "",
	} {
		if got := ruleKind([]byte(data)); got != want {
			t.Errorf("%q: %q, want %q", data, got, want)
		}
	}
}
