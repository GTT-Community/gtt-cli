package bootstrap

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/GTT-Community/gtt-cli/internal/core"
	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// The proof of a person. A working copy that asks for it (the Bootstrap's `gtt-human.sh setup` leaves the record) writes
// nothing for the person without one, and the Bootstrap is the one that verifies. This side produces it, for an act the
// person has already confirmed: a token signed with their key for that act and those arguments, or, for what ratifies,
// the passphrase they type. The format is the Bootstrap's (gtt_human.py).

const (
	proofRecord  = ".gtt/local/human-proof.json"
	passEnv      = "GTT_HUMAN_PASS"
	tokenEnv     = "GTT_HUMAN_PROOF"
	effectRatify = "ratify"
)

// proof returns what the process of this request gets in its environment to prove the person, or nothing when the
// request writes nothing for them or the working copy does not ask. args are the name=value arguments that are sent.
func (r *Runtime) proof(op ports.Operation, req ports.OperationRequest, args []string) ([]string, error) {
	if !op.HumanAuthority || !req.Apply {
		return nil, nil
	}
	if op.HumanWhen == "frozen" { // the Bootstrap asks nothing of this act before the freeze: neither does the key
		if _, err := os.Stat(filepath.Join(r.root, "gtt-domain", ".frozen")); err != nil {
			return nil, nil
		}
	}
	if _, err := os.Stat(filepath.Join(r.root, filepath.FromSlash(proofRecord))); os.IsNotExist(err) {
		return nil, nil
	}
	if req.Passphrase != "" {
		return []string{passEnv + "=" + req.Passphrase}, nil
	}
	if op.Effect == effectRatify {
		if os.Getenv(passEnv) != "" {
			return nil, nil // the person already gave it to this process
		}
		if r.ask == nil {
			return nil, &core.Error{Code: core.ExitCancelled, Unmodified: true,
				What: fmt.Sprintf("%q ratifies: it takes your GTT passphrase.", req.Operation),
				Next: "Run it on your own terminal, where you can type it."}
		}
		typed, err := r.ask(req.Operation)
		if err != nil {
			return nil, err
		}
		return []string{passEnv + "=" + typed}, nil
	}
	said := map[string]string{}
	for _, a := range args {
		if name, value, ok := strings.Cut(a, "="); ok && name != "confirmed_by_human" {
			said[name] = value
		}
	}
	token, err := signAct(r.root, req.Operation, said, time.Now())
	if err != nil {
		return nil, &core.Error{Code: core.ExitCancelled, Unmodified: true,
			What: "Your GTT key could not be read, so this act cannot be proven yours.", Why: err.Error(),
			Next: "Run `bash .gtt/scripts/gtt-human.sh setup` in this project."}
	}
	return []string{tokenEnv + "=" + token}, nil
}

// signAct makes the token for one act with its arguments, good once and for two minutes.
func signAct(root, op string, args map[string]string, now time.Time) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(filepath.Join(home, ".gtt", "human", "key"))
	if err != nil {
		return "", err
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(key) < 16 {
		return "", fmt.Errorf("the key is not readable as a key")
	}
	real, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(real); err == nil {
		real = resolved
	}
	project := sha256.Sum256([]byte(real))
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	payload, err := json.Marshal(map[string]any{"op": op, "args": args, "project": hex.EncodeToString(project[:])[:16],
		"at": now.Unix(), "nonce": hex.EncodeToString(nonce)})
	if err != nil {
		return "", err
	}
	part := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(part))
	return "v1." + part + "." + hex.EncodeToString(mac.Sum(nil)), nil
}
