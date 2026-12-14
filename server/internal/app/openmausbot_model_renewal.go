package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"
)

type OpenMausBotRenewalRuntime interface {
	CheckOpenMausBotRenewal(context.Context, OpenMausBotModelCapability, string) error
}

type openMausBotRenewalStore interface {
	RenewOpenMausBotModelTurn(context.Context, OpenMausBotModelCapability, []byte, []byte) (time.Time, error)
}

var errRenewalUnavailable = errors.New("OpenMausBot model renewal is unavailable")

// Renew never creates a turn. The live managed instance must prove the original
// execution again, and the store atomically replaces its still-current digest.
func (s *OpenMausBotModelCapabilityService) Renew(ctx context.Context, token, bridge string, runtime OpenMausBotRenewalRuntime) (string, error) {
	current, err := s.Verify(ctx, token)
	if err != nil || runtime == nil || bridge == "" || current.RuntimeExecutionID == "" || current.RuntimeMessageID == "" ||
		time.Until(current.ExpiresAt) > 10*time.Minute {
		return "", errRenewalUnavailable
	}
	store, ok := s.store.(openMausBotRenewalStore)
	if !ok || runtime.CheckOpenMausBotRenewal(ctx, current, bridge) != nil {
		return "", errRenewalUnavailable
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", errRenewalUnavailable
	}
	next := OpenMausBotModelCapabilityPrefix + base64.RawURLEncoding.EncodeToString(secret[:])
	oldDigest, newDigest := sha256.Sum256([]byte(token)), sha256.Sum256([]byte(next))
	expires, err := store.RenewOpenMausBotModelTurn(ctx, current, oldDigest[:], newDigest[:])
	if err != nil || !expires.After(current.ExpiresAt) {
		return "", errRenewalUnavailable
	}
	return next, nil
}
