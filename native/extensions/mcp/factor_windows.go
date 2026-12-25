package mcp

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	_ "embed"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Factor approves a request with the owner's authenticator app. The digits go
// from the approval card to this server sealed, for one request, and never
// through the conversation.
type Factor struct {
	Approvals
	Public, URI string
	dir         string
	key         *rsa.PrivateKey
	now         func() time.Time
}

const (
	factorKey   = "approval-key.dpapi"
	factorSeed  = "authenticator.dpapi"
	otpFailures = 5
	otpWindow   = 15 * time.Minute
	otpPerDay   = 20 // Else a stolen token could guess 480 times a day.
	otpStep     = 30
)

// Sealed is what the card sends: the request it showed, and the digits.
type sealedProof struct {
	Code string `json:"code"`
	Hash string `json:"hash"`
	OTP  string `json:"otp"`
}

// enrolment binds the authenticator to the owner and the operations.
type enrolment struct {
	Binding string `json:"binding"`
	Seed    string `json:"seed"`
	Step    int64  `json:"step"`
}

type otpLimit struct {
	Failures []float64 `json:"failures"`
	Last     int64     `json:"last"`
}

// CreateFactorKey makes the key that the card seals to, once per state folder.
func CreateFactorKey(dir string) error {
	path := filepath.Join(dir, factorKey)
	if _, err := os.Lstat(path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		return err
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	if raw, err = protect(raw); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if err = errors.Join(err, f.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

// LoadFactor opens the key next to the state of the server.
func LoadFactor(s Approvals) (*Factor, error) {
	dir := filepath.Dir(s.Queue.Service.DB.Path)
	raw, err := readProtected(filepath.Join(dir, factorKey))
	if err != nil {
		return nil, fmt.Errorf("承認カードの鍵を読めません：%w", err)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(raw)
	key, ok := parsed.(*rsa.PrivateKey)
	if err != nil || !ok || key.Size() != 384 {
		return nil, fmt.Errorf("承認カードの鍵が不正です")
	}
	spki, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, err
	}
	public := base64.StdEncoding.EncodeToString(spki)
	return &Factor{Approvals: s, Public: public, URI: "ui://ai-org/approve-" + hash(public)[:16] + "-v1.html", dir: dir, key: key, now: time.Now}, nil
}

func readProtected(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<16 {
		return nil, ErrStorage
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return unprotect(raw)
}

//go:embed approval.html
var approvalCard string

// Card is the page that shows a request and seals the digits.
func (f *Factor) Card() string {
	return strings.NewReplacer("__KEY__", f.Public, "\r\n", "\n").Replace(approvalCard)
}

func (f *Factor) enrolled() bool {
	info, err := os.Lstat(filepath.Join(f.dir, factorSeed))
	return err == nil && info.Mode().IsRegular()
}

// Show adds what the card displays to a proposal that waits for the owner.
// Without an enrolled authenticator the request is approved on this PC.
func (f *Factor) Show(ctx context.Context, p Proposal) (Proposal, string, error) {
	if p.Status != "pending_local_approval" || !f.enrolled() {
		return p, "", nil
	}
	r, err := f.Review(ctx, p.Code)
	if err != nil {
		return Proposal{}, "", err
	}
	p.Status = "pending_approval"
	p.Message = "Review in the ai-org approval card. Never ask for a six-digit code in chat. Local approval remains available. Retry unchanged to retrieve job_id."
	return p, reviewText(p.Code, r), nil
}

var actionNames = map[string]string{
	"excel": "Excel 新規作成", "powerpoint": "PowerPoint 新規作成", "browser": "許可サイトの閲覧",
	"claude_app": "Claude アプリへ送信", "gemini_app": "Gemini アプリへ送信", "research": "Claude と Gemini へ送信",
	"codex": "Codex にコード案を依頼", "claude_code": "Claude Code にコード案を依頼",
}

// reviewText is exactly what the card shows. The card returns its hash, so the
// digits approve this text and nothing else.
func reviewText(code string, r PendingAsk) string {
	a := r.Args
	action, operation := actionNames[a.Operation], a.Operation
	args := map[string]any{"case_id": a.Case, "request_key": a.Key, "task": a.Task}
	if operation == "" {
		action, operation = "外部 AI に調査を依頼 • "+a.Profile, "request_research"
		args["profile"] = a.Profile
	} else {
		args["operation"] = operation
	}
	proof := hash(pyJSON(map[string]any{"project": r.Project, "args": args, "control": r.Control, "binding": r.Binding}))
	return strings.Join([]string{action, "プロジェクト　" + r.Project, "案件　" + a.Case, code, "依頼内容", visible(a.Task), "",
		"依頼キー　" + a.Key, "操作　" + operation, "照合値　" + proof}, "\n")
}

// visible spells out every character that could hide or reorder text.
func visible(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || unicode.IsGraphic(r):
			b.WriteRune(r)
		case r == '\t':
			b.WriteString(`'\t'`)
		case r == '\r':
			b.WriteString(`'\r'`)
		case r < 0x100:
			fmt.Fprintf(&b, `'\x%02x'`, r)
		case r < 0x10000:
			fmt.Fprintf(&b, `'\u%04x'`, r)
		default:
			fmt.Fprintf(&b, `'\U%08x'`, r)
		}
	}
	return b.String()
}

// Submitted answers the card. It never says why something was refused.
type Submitted struct {
	Status string `json:"status"`
	Job    string `json:"job_id,omitempty"`
}

// Submit queues the request if its card and the digits are right. Five wrong
// answers in 15 minutes or twenty in a day lock it, for every request together;
// the approval on this PC stays open. A failure to store is no attempt, and
// leaves the digits unused. The hash proves what the card had, not what a
// tampered chat app showed, so the owner must trust the app that draws the card.
func (f *Factor) Submit(ctx context.Context, p Principal, sealed string) Submitted {
	denied := Submitted{Status: "denied"}
	client := f.Config.Clients[f.Config.Owner.LocalClient]
	if p.ClientID != f.Config.Owner.LocalClient || p.Subject != client.Project || !client.Enabled || !contains(p.Scopes, baseScopes) || !f.enrolled() {
		return denied
	}
	reply := denied
	err := f.Queue.Service.DB.changeJournal(ctx, func(db connection, root *os.Root) error {
		at := f.now()
		now := float64(at.UnixMicro()) / 1e6
		limit, err := readLimit(db, now)
		if err != nil {
			return err
		}
		if limit.locked(now) {
			reply = Submitted{Status: "locked"}
			return nil
		}
		code, r, step, err := f.open(db, p, sealed, at, limit.Last)
		if err != nil {
			// The attempt is kept, whatever was wrong with it.
			limit.Failures = append(limit.Failures, now)
			if err = appendEvent(ctx, db, root, auditEvent{At: journalTime(), Actor: p.ClientID, Project: p.Subject, Action: "otp.check", Outcome: "denied"}); err != nil {
				return err
			}
			return writeLimit(db, limit, now)
		}
		limit.Last = step
		if err = writeLimit(db, limit, now); err != nil {
			return err
		}
		job, err := f.commit(ctx, db, root, code, r, "owner-otp")
		reply = Submitted{job.Status, job.ID}
		return err
	})
	if err != nil {
		return denied
	}
	return reply
}

var cardCode = regexp.MustCompile(`^[A-F0-9]{12}$`)

func (f *Factor) open(db connection, p Principal, sealed string, at time.Time, last int64) (string, PendingAsk, int64, error) {
	fail := func() (string, PendingAsk, int64, error) { return "", PendingAsk{}, 0, ErrDenied }
	if len(sealed) != 512 {
		return fail()
	}
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return fail()
	}
	if raw, err = rsa.DecryptOAEP(sha256.New(), nil, f.key, raw, nil); err != nil {
		return fail()
	}
	var proof sealedProof
	if json.Unmarshal(raw, &proof) != nil || !cardCode.MatchString(proof.Code) {
		return fail()
	}
	r, err := f.pending(db, proof.Code)
	if err != nil || r.Project != p.Subject || subtle.ConstantTimeCompare([]byte(hash(reviewText(proof.Code, r))), []byte(proof.Hash)) != 1 {
		return fail()
	}
	if raw, err = readProtected(filepath.Join(f.dir, factorSeed)); err != nil {
		return fail()
	}
	var e enrolment
	if json.Unmarshal(raw, &e) != nil || e.Binding != f.Config.Binding {
		return fail()
	}
	seed, err := base32.StdEncoding.DecodeString(e.Seed)
	if err != nil || len(seed) < 16 {
		return fail()
	}
	step := matchOTP(seed, proof.OTP, at)
	if step <= max(last, e.Step) {
		return fail()
	}
	return proof.Code, r, step, nil
}

var sixDigits = regexp.MustCompile(`^[0-9]{6}$`)

// matchOTP returns the time step of the digits, this one or the last, or -1.
func matchOTP(seed []byte, digits string, at time.Time) int64 {
	if !sixDigits.MatchString(digits) {
		return -1
	}
	step := at.Unix() / otpStep
	for _, t := range []int64{step, step - 1} {
		if subtle.ConstantTimeCompare([]byte(otp(seed, t)), []byte(digits)) == 1 {
			return t
		}
	}
	return -1
}

// otp is RFC 6238 with SHA-1, six digits and 30 seconds, as the common apps use.
func otp(seed []byte, step int64) string {
	mac := hmac.New(sha1.New, seed)
	_ = binary.Write(mac, binary.BigEndian, step)
	sum := mac.Sum(nil)
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(sum[sum[19]&15:])&0x7fffffff%1e6)
}

func (l otpLimit) locked(now float64) bool {
	recent := 0
	for _, t := range l.Failures {
		if t > now-otpWindow.Seconds() {
			recent++
		}
	}
	return recent >= otpFailures || len(l.Failures) >= otpPerDay
}

// readLimit keeps the failures of a day. The Python server keeps 15 minutes.
func readLimit(db connection, now float64) (otpLimit, error) {
	limit := otpLimit{Last: -1}
	raw, err := db.one("SELECT data FROM oauth WHERE kind='otp_limit' AND proof='owner'")
	if err == ErrUnavailable {
		return limit, nil
	}
	if err != nil {
		return limit, err
	}
	if json.Unmarshal(raw, &limit) != nil {
		return limit, ErrStorage
	}
	limit.Failures = slices.DeleteFunc(limit.Failures, func(t float64) bool { return t <= now-24*time.Hour.Seconds() })
	return limit, nil
}

func writeLimit(db connection, limit otpLimit, now float64) error {
	if limit.Failures == nil {
		limit.Failures = []float64{}
	}
	data := encode(limit)
	if err := db.rows("INSERT OR REPLACE INTO oauth VALUES('otp_limit','owner','!factor',?,CAST(? AS REAL))", nil, data, stampTime(now+24*time.Hour.Seconds())); err != nil {
		return err
	}
	_, err := db.one("SELECT 1 FROM oauth WHERE kind='otp_limit' AND proof='owner' AND data=?", data)
	return err
}
