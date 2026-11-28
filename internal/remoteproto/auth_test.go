package remoteproto

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDeviceProofAndLANAuthority(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	r := httptest.NewRequest("POST", "https://hub.example/api/spaces/one/tasks", nil)
	now := time.Now()
	body := []byte("one")
	Sign(r, "token", key, body)
	if !Verify(r, pub, body, now) {
		t.Fatal("valid proof rejected")
	}
	if Verify(r, pub, []byte("changed"), now) || Verify(r, pub, body, now.Add(2*time.Minute)) {
		t.Fatal("stale or changed request accepted")
	}
	r.URL.Path = "/api/spaces/two/tasks"
	if Verify(r, pub, body, now) {
		t.Fatal("substituted target accepted")
	}
	workspace := Identity{ID: "hub", PublicKey: pub}
	g := Grant{HubID: "hub", SpaceID: "one", Controller: Identity{ID: "B", PublicKey: pub}, Host: Identity{ID: "A", PublicKey: pub}, Policy: 4, Expires: now.Add(3 * time.Minute).Unix()}
	sign, err := ParseGrant(IssueGrant(g, key))
	if err != nil {
		t.Fatal(err)
	}
	if !sign.Valid(workspace, "A", "one", 4, now) || sign.Valid(workspace, "A", "two", 4, now) || sign.Valid(workspace, "A", "one", 5, now) || sign.Valid(workspace, "A", "one", 4, now.Add(5*time.Minute)) {
		t.Fatal("LAN scope, revocation or expiry check failed")
	}
	sign.Grant.Host.ID = "C"
	if sign.Valid(workspace, "C", "one", 4, now) {
		t.Fatal("tampered grant accepted")
	}
}

func TestCanonicalSignaturesIgnoreUnknownJSONFields(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	id := NewID()
	pi := PairInput{
		Identity: Identity{ID: id, PublicKey: pub},
		Code:     "  abcde-123456 ",
		Name:     "DevBox",
		Platform: "linux",
		Role:     Workstation,
	}
	pi.Sign(key)
	// Simulate a future client sending an unknown extra field in PairInput JSON.
	rawMap := map[string]any{}
	b, _ := json.Marshal(pi)
	_ = json.Unmarshal(b, &rawMap)
	rawMap["futureOptionalField"] = "v2-extra"
	withExtra, _ := json.Marshal(rawMap)
	var decoded PairInput
	if err := json.Unmarshal(withExtra, &decoded); err != nil {
		t.Fatal(err)
	}
	decoded.Code = "ABCDE-123456"
	if !decoded.Valid() {
		t.Fatal("PairInput canonical signature failed after unknown field round-trip")
	}

	// Simulate a future Hub issuing a Grant with an extra field inside Grant.
	g := Grant{HubID: "hub", SpaceID: "s1", UserID: "u1", Controller: Identity{ID: "c1", PublicKey: pub}, Host: Identity{ID: "h1", PublicKey: pub}, Policy: 1, Expires: time.Now().Add(time.Minute).Unix()}
	tok := IssueGrant(g, key)
	rawGrant, _ := base64.RawURLEncoding.DecodeString(tok)
	var sgMap map[string]any
	_ = json.Unmarshal(rawGrant, &sgMap)
	sgMap["grant"].(map[string]any)["futureGrantField"] = true
	mutatedRaw, _ := json.Marshal(sgMap)
	var sg SignedGrant
	if err := json.Unmarshal(mutatedRaw, &sg); err != nil {
		t.Fatal(err)
	}
	if !sg.Authentic(Identity{ID: "hub", PublicKey: pub}, "h1", "s1") {
		t.Fatal("SignedGrant canonical verification failed after unknown field round-trip")
	}
}

func TestLANKeyTagRejectsMITMIdentity(t *testing.T) {
	realPub, _, _ := ed25519.GenerateKey(rand.Reader)
	mitmPub, _, _ := ed25519.GenerateKey(rand.Reader)
	code := FormatLANTicketCode(realPub, "482910")
	tag, canonical, ok := ParseLANTicketCode(code)
	if !ok || canonical != code {
		t.Fatalf("unexpected code parse: ok=%v canonical=%q", ok, canonical)
	}
	if !VerifyLANKeyTag(realPub, tag) {
		t.Fatal("expected real public key to match tag")
	}
	if VerifyLANKeyTag(mitmPub, tag) {
		t.Fatal("MITM public key unexpectedly matched tag")
	}
	if !ValidPeerAddress("macbook.tailnet.ts.net:8091") || !ValidPeerAddress("100.64.1.22:8091") || ValidPeerAddress("0.0.0.0:8091") {
		t.Fatal("ValidPeerAddress hostname/CGNAT/unspecified check failed")
	}
}
