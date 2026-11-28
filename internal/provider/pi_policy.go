package provider

import (
	_ "embed"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"lever/internal/model"
)

//go:embed pi_policy.mjs
var piPolicyExtension []byte

var piFastTiers = []string{"priority", "fast"}
var piUltrafastTiers = []string{"ultrafast"}
var piPermissions = []string{"ask", "accept_edits", "full_access"}

const piDefaultPermission = "ask"

func piModelSpeeds(m object) []string {
	var raw []string
	for _, tier := range arr(m["serviceTiers"]) {
		raw = append(raw, str(obj(tier)["id"]))
	}
	return model.CanonicalSpeeds(raw, false)
}

func piModelSupportsSpeed(m object, speed string) bool {
	if speed == model.SpeedStandard {
		return true
	}
	return slices.Contains(piModelSpeeds(m), speed)
}

func preparePiPolicy(in Input) (string, []string, error) {
	permission := in.Selection.Permission
	if permission == "" {
		permission = piDefaultPermission
	}
	if !slices.Contains(piPermissions, permission) {
		return "", nil, errors.New("Unsupported Pi tool policy")
	}
	speed := in.Selection.EffectiveSpeed()
	if permission == "full_access" && speed == model.SpeedStandard {
		return "", nil, nil
	}
	dir, err := os.MkdirTemp(in.Assets, ".pi-policy-")
	if err != nil {
		return "", nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "policy.mjs"), piPolicyExtension, 0600); err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	tiers := ""
	switch speed {
	case model.SpeedFast:
		tiers = strings.Join(piFastTiers, ",")
	case model.SpeedUltrafast:
		tiers = strings.Join(piUltrafastTiers, ",")
	}
	return dir, []string{"LEVER_PI_POLICY=" + permission, "LEVER_PI_POLICY_READY=" + filepath.Join(dir, "ready"), "LEVER_PI_SERVICE_TIERS=" + tiers}, nil
}
