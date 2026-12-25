package mcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// One key for all tests: making it takes a second.
var testKey = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "aiorg-factor-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err = CreateFactorKey(dir); err != nil {
		return nil, err
	}
	first, err := os.ReadFile(filepath.Join(dir, factorKey))
	if err == nil {
		err = CreateFactorKey(dir) // Never a second time.
	}
	if again, e := os.ReadFile(filepath.Join(dir, factorKey)); e != nil || !bytes.Equal(first, again) {
		return nil, ErrStorage
	}
	return first, err
})

type factorFixture struct {
	approvalFixture
	card *Factor
	seed []byte
	at   time.Time
}

func newFactor(t *testing.T) *factorFixture {
	t.Helper()
	f := newApproval(t)
	dir := filepath.Dir(f.Queue.Service.DB.Path)
	key, err := testKey()
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, factorKey), key, 0600)
	}
	if err != nil {
		t.Fatal(err)
	}
	factor, err := LoadFactor(f.Approvals)
	if err != nil {
		t.Fatal(err)
	}
	x := &factorFixture{f, factor, []byte("a synthetic seed 123"), time.Now()}
	factor.now = func() time.Time { return x.at }
	x.enrol(enrolment{f.Config.Binding, base32.StdEncoding.EncodeToString(x.seed), -1})
	return x
}

func (x *factorFixture) enrol(e enrolment) {
	x.t.Helper()
	raw, err := protect([]byte(encode(e)))
	if err == nil {
		err = os.WriteFile(filepath.Join(x.card.dir, factorSeed), raw, 0600)
	}
	if err != nil {
		x.t.Fatal(err)
	}
}

func (x *factorFixture) show(a Ask) string {
	x.t.Helper()
	p, text, err := x.card.Show(context.Background(), x.propose(a))
	if err != nil || p.Status != "pending_approval" || !strings.Contains(text, "\n"+p.Code+"\n") {
		x.t.Fatal(p, text, err)
	}
	return text
}

func (x *factorFixture) seal(v any) string {
	x.t.Helper()
	raw, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, &x.card.key.PublicKey, []byte(encode(v)), nil)
	if err != nil {
		x.t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func (x *factorFixture) digits() string { return otp(x.seed, x.at.Unix()/otpStep) }

func (x *factorFixture) proof(text string) sealedProof {
	return sealedProof{strings.Split(text, "\n")[3], hash(text), x.digits()}
}

func (x *factorFixture) submit(sealed string) string {
	return x.card.Submit(context.Background(), x.owner, sealed).Status
}

func TestFactorOne(t *testing.T) {
	x := newFactor(t)
	text := x.show(x.ask)
	sealed := x.seal(x.proof(text))
	done := make(chan Submitted, 4)
	for range 4 {
		go func() { done <- x.card.Submit(context.Background(), x.owner, sealed) }()
	}
	id := ""
	for range 4 {
		if r := <-done; r.Status == "queued" {
			if id != "" || !jobID.MatchString(r.Job) {
				t.Error("twice", r)
			}
			id = r.Job
		} else if r != (Submitted{Status: "denied"}) {
			t.Error(r)
		}
	}
	if !x.allowed(id) {
		t.Fatal("not authorized", id)
	}
	x.holds("records", "(SELECT count(*) FROM jobs)=1 AND (SELECT count(*) FROM audit WHERE action='otp.check' AND outcome='denied')=3 AND (SELECT count(*) FROM audit WHERE actor='owner-otp' AND action='pc.approve_one')=1")
	for _, secret := range []string{sealed, x.digits()} {
		if raw, err := os.ReadFile(x.Queue.Service.DB.Path); err != nil || bytes.Contains(raw, []byte(secret)) {
			t.Error("kept a secret", err)
		}
	}
	p, text, err := x.card.Show(context.Background(), x.propose(x.ask))
	if err != nil || text != "" || p.Job != id {
		t.Error(p, text, err)
	}
}

func TestFactorDigits(t *testing.T) {
	// RFC 6238, appendix B, last six digits.
	seed := []byte("12345678901234567890")
	for at, want := range map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037", 20000000000: "353130"} {
		if got := matchOTP(seed, want, time.Unix(at, 0)); got != at/30 {
			t.Error(at, got)
		}
		if matchOTP(seed, want, time.Unix(at+30, 0)) != at/30 || matchOTP(seed, want, time.Unix(at+60, 0)) != -1 || matchOTP(seed, want, time.Unix(at-30, 0)) != -1 {
			t.Error("other times", at)
		}
	}
	for _, bad := range []string{"", "28708", "2870820", "287082\n", "２８７０８２", "invalid"} {
		if matchOTP(seed, bad, time.Unix(59, 0)) != -1 {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestFactorOnce(t *testing.T) {
	x := newFactor(t)
	first := x.show(x.ask)
	other := x.ask
	other.Key = "second"
	second := x.show(other)
	if got := x.submit(x.seal(x.proof(first))); got != "queued" {
		t.Fatal(got)
	}
	x.change("UPDATE jobs SET status='completed'")
	if got := x.submit(x.seal(x.proof(second))); got != "denied" {
		t.Error("the same digits again", got)
	}
	x.at = x.at.Add(-30 * time.Second)
	if got := x.submit(x.seal(x.proof(second))); got != "denied" {
		t.Error("earlier digits", got)
	}
	x.at = x.at.Add(60 * time.Second)
	if got := x.submit(x.seal(x.proof(second))); got != "queued" {
		t.Error("new digits", got)
	}
}

func TestFactorRefused(t *testing.T) {
	x := newFactor(t)
	text := x.show(x.ask)
	good := x.proof(text)
	study := x.show(Ask{Case: x.ask.Case, Profile: "claude", Key: "study", Task: "調べる"})
	fresh := func() { x.change("DELETE FROM oauth WHERE kind='otp_limit'") }
	for why, sealed := range map[string]string{
		"empty":           "",
		"short":           "x",
		"not sealed":      strings.Repeat("A", 512),
		"no base64":       strings.Repeat("!", 512),
		"other text":      x.seal(sealedProof{good.Code, hash(text + "!"), good.OTP}),
		"other request":   x.seal(sealedProof{good.Code, hash(study), good.OTP}),
		"other code":      x.seal(sealedProof{"AAAAAAAAAAAA", good.Hash, good.OTP}),
		"code form":       x.seal(sealedProof{"' OR 1=1 --", good.Hash, good.OTP}),
		"no digits":       x.seal(sealedProof{good.Code, good.Hash, ""}),
		"wrong digits":    x.seal(sealedProof{good.Code, good.Hash, "invalid"}),
		"number":          x.seal(map[string]any{"code": good.Code, "hash": good.Hash, "otp": 123456}),
		"not an object":   x.seal("text"),
		"sealed and more": x.seal(good) + "A",
	} {
		if got := x.submit(sealed); got != "denied" {
			t.Error(why, got)
		}
		x.holds("counted "+why, "(SELECT json_array_length(data,'$.failures') FROM oauth WHERE kind='otp_limit')=1")
		fresh()
	}
	sealed := x.seal(good)
	for why, p := range map[string]Principal{
		"nobody":  {},
		"client":  {"one", "other", baseScopes},
		"project": {"two", "client", baseScopes},
		"scopes":  {"one", "client", baseScopes[:4]},
	} {
		if got := x.card.Submit(context.Background(), p, sealed); got != (Submitted{Status: "denied"}) {
			t.Error(why, got)
		}
	}
	x.holds("strangers cannot lock the owner out", "NOT EXISTS(SELECT 1 FROM oauth WHERE kind='otp_limit')")
	seed := base32.StdEncoding.EncodeToString(x.seed)
	for why, e := range map[string]enrolment{
		"other owner":      {strings.Repeat("0", 64), seed, -1},
		"used to register": {x.Config.Binding, seed, x.at.Unix() / otpStep},
		"no seed":          {x.Config.Binding, "", -1},
		"bad seed":         {x.Config.Binding, "a!", -1},
	} {
		x.enrol(e)
		if got := x.submit(sealed); got != "denied" {
			t.Error(why, got)
		}
		fresh()
	}
	path := filepath.Join(x.card.dir, factorSeed)
	if err := os.WriteFile(path, []byte("not protected"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := x.submit(sealed); got != "denied" {
		t.Error("unreadable enrolment", got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := x.submit(sealed); got != "denied" {
		t.Error("not enrolled", got)
	}
	if p, text, err := x.card.Show(context.Background(), x.propose(x.ask)); err != nil || text != "" || p.Status != "pending_local_approval" {
		t.Error("approval on this PC", p, text, err)
	}
	x.enrol(enrolment{x.Config.Binding, seed, -1})
	fresh()
	x.change("UPDATE oauth SET expires=1 WHERE kind='pc_pending'")
	if got := x.submit(sealed); got != "denied" {
		t.Error("expired", got)
	}
	x.holds("nothing queued", "NOT EXISTS(SELECT 1 FROM jobs)")
}

func TestFactorLock(t *testing.T) {
	x := newFactor(t)
	text := x.show(x.ask)
	for i := range otpFailures {
		if got := x.submit(x.seal(sealedProof{strings.Split(text, "\n")[3], hash(text), "000000"})); got != "denied" && x.digits() != "000000" {
			t.Fatal(i, got)
		}
	}
	if got := x.submit(x.seal(x.proof(text))); got != "locked" {
		t.Error(got)
	}
	// Neither a restart nor a new request opens it, only time.
	again, err := LoadFactor(x.Approvals)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Submit(context.Background(), x.owner, x.seal(x.proof(text))); got.Status != "locked" {
		t.Error("after a restart", got)
	}
	x.holds("a lock is no attempt", "(SELECT json_array_length(data,'$.failures') FROM oauth WHERE kind='otp_limit')=5 AND NOT EXISTS(SELECT 1 FROM jobs)")
	x.at = x.at.Add(otpWindow - time.Second)
	if got := x.submit(x.seal(x.proof(text))); got != "locked" {
		t.Error("too early", got)
	}
	x.at = x.at.Add(2 * time.Second)
	if got := x.submit(x.seal(x.proof(text))); got != "queued" {
		t.Error("after 15 minutes", got)
	}
	x.change("UPDATE oauth SET data='x' WHERE kind='otp_limit'")
	x.at = x.at.Add(time.Minute)
	if got := x.submit(x.seal(x.proof(text))); got != "denied" {
		t.Error("unreadable limit", got)
	}
}

func TestFactorDay(t *testing.T) {
	x := newFactor(t)
	text := x.show(x.ask)
	bad := func() string { return x.submit("no proof") }
	// Wrong answers at once do not get past the limit.
	done := make(chan string, 12)
	for range 12 {
		go func() { done <- bad() }()
	}
	count := map[string]int{}
	for range 12 {
		count[<-done]++
	}
	if count["denied"] != otpFailures || count["locked"] != 12-otpFailures {
		t.Error(count)
	}
	start := x.at
	for range 3 {
		x.at = x.at.Add(otpWindow + time.Second)
		for range otpFailures {
			if got := bad(); got != "denied" {
				t.Fatal(got)
			}
		}
	}
	x.at = x.at.Add(otpWindow + time.Second)
	x.change("UPDATE oauth SET expires=4102444800 WHERE kind='pc_pending'")
	if got := x.submit(x.seal(x.proof(text))); got != "locked" {
		t.Error("twenty in a day", got)
	}
	x.at = start.Add(24*time.Hour + time.Second)
	if got := x.submit(x.seal(x.proof(text))); got != "queued" {
		t.Error("the next day", got)
	}
}

func TestFactorNoTrace(t *testing.T) {
	x := newFactor(t)
	sealed := x.seal(x.proof(x.show(x.ask)))
	x.change("CREATE TRIGGER fail BEFORE INSERT ON jobs BEGIN SELECT RAISE(ABORT,'fail'); END")
	if got := x.card.Submit(context.Background(), x.owner, sealed); got != (Submitted{Status: "denied"}) {
		t.Error(got)
	}
	x.holds("digits not used up", "NOT EXISTS(SELECT 1 FROM oauth WHERE kind='otp_limit')")
	x.change("DROP TRIGGER fail")
	x.change("CREATE TRIGGER fail BEFORE INSERT ON oauth WHEN new.kind='otp_limit' BEGIN SELECT RAISE(ABORT,'fail'); END")
	if got := x.submit(sealed); got != "denied" {
		t.Error("approved without the record of the digits", got)
	}
	x.holds("nothing queued", "NOT EXISTS(SELECT 1 FROM jobs)")
	x.change("DROP TRIGGER fail")
	if got := x.submit(sealed); got != "queued" {
		t.Error(got)
	}
}

func TestFactorText(t *testing.T) {
	r := PendingAsk{"one", Ask{Case: "case-1", Operation: "codex", Key: "k", Task: "一\n二\t\r\x00\u202e\u2028\u00ad\U000e0001\U0010ffff😀"}, "", "b"}
	text := reviewText("ABCDEF012345", r)
	if !strings.HasPrefix(text, "Codex にコード案を依頼\nプロジェクト　one\n案件　case-1\nABCDEF012345\n依頼内容\n一\n二'\\t''\\r''\\x00''\\u202e''\\u2028''\\xad''\\U000e0001''\\U0010ffff'😀\n\n依頼キー　k\n操作　codex\n照合値　") {
		t.Errorf("%q", text)
	}
	other := r
	other.Control = "stopped"
	if reviewText("ABCDEF012345", other) == text {
		t.Error("the stop is part of it")
	}
	r.Args.Operation, r.Args.Profile = "", "claude"
	if text = reviewText("ABCDEF012345", r); !strings.HasPrefix(text, "外部 AI に調査を依頼 • claude\n") || !strings.Contains(text, "\n操作　request_research\n") {
		t.Error(text)
	}
	for _, operation := range operations {
		if actionNames[operation] == "" {
			t.Error("no name for", operation)
		}
	}
}

func TestFactorKey(t *testing.T) {
	x := newFactor(t)
	card := x.card.Card()
	if strings.Contains(card, "__KEY__") || !strings.Contains(card, x.card.Public) || !strings.HasPrefix(x.card.URI, "ui://ai-org/approve-") || !strings.HasSuffix(x.card.URI, "-v1.html") || strings.Contains(card, base32.StdEncoding.EncodeToString(x.seed)) {
		t.Error("card")
	}
	if python, err := os.ReadFile(filepath.Join("..", "..", "..", "extensions", "mcp", "approval.html")); err == nil && strings.ReplaceAll(string(python), "\r\n", "\n") != strings.ReplaceAll(approvalCard, "\r\n", "\n") {
		t.Error("the two servers show other cards")
	}
	secret := []byte("synthetic")
	sealed, err := protect(secret)
	if err != nil || bytes.Contains(sealed, secret) {
		t.Fatal(err)
	}
	if got, err := unprotect(sealed); err != nil || !bytes.Equal(got, secret) {
		t.Error(err)
	}
	sealed[len(sealed)-1] ^= 1
	if _, err = unprotect(sealed); err == nil {
		t.Error("changed")
	}
	if _, err = protect(nil); err == nil {
		t.Error("nothing to protect")
	}
	path := filepath.Join(x.card.dir, factorKey)
	other, err := protect([]byte("no key"))
	if err != nil {
		t.Fatal(err)
	}
	for why, raw := range map[string][]byte{"no key": other, "not protected": secret, "large": make([]byte, 1<<16+1)} {
		if err = os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = LoadFactor(x.Approvals); err == nil {
			t.Error(why)
		}
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err = LoadFactor(x.Approvals); err == nil {
		t.Error("missing")
	}
	var limit otpLimit
	if json.Unmarshal([]byte(`{"failures": [1.5], "last": 7}`), &limit) != nil || limit.Last != 7 {
		t.Error("the form of the Python server", limit)
	}
}
