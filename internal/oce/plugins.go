package oce

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
)

// Archive is raw archive content; encoding/json applies the required base64 encoding.
type PluginArchive struct {
	Archive          []byte `json:"archiveBase64"`
	MarketplaceEntry string `json:"marketplaceEntry,omitempty"`
}
type PluginRelease struct {
	Name          string `json:"name"`
	Version       string `json:"version,omitempty"`
	Digest        string `json:"digest"`
	ArchiveSHA256 string `json:"archiveSha256"`
}
type GitPluginSource struct {
	RepositoryURL string
	Commit        string
}

var validDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (c *Client) PreviewPluginArchive(ctx context.Context, ns string, in PluginArchive) (*PluginRelease, error) {
	if len(in.Archive) == 0 {
		return nil, ErrInvalid
	}
	release, err := object[PluginRelease](ctx, c, "POST", nsPath(ns, "plugin-releases", "preview"), nil, in, 200)
	if err != nil {
		return nil, err
	}
	if !validDigest.MatchString(release.Digest) || !matchesArchive(in.Archive, release.ArchiveSHA256) {
		return nil, ErrProtocol
	}
	return release, nil
}
func matchesArchive(archive []byte, pin string) bool {
	h := sha256.Sum256(archive)
	return hex.EncodeToString(h[:]) == pin
}

// PublishPluginArchive takes the explicitly pinned digest and checksum. The caller
// compares the preview to both declared pins before requesting publication.
func (c *Client) PublishPluginArchive(ctx context.Context, ns string, in PluginArchive, digest, archiveSHA256 string) (*PluginRelease, error) {
	if len(in.Archive) == 0 || !validDigest.MatchString(digest) || !matchesArchive(in.Archive, archiveSHA256) {
		return nil, ErrInvalid
	}
	body := struct {
		PluginArchive
		Digest        string `json:"digest"`
		ArchiveSHA256 string `json:"archiveSha256"`
	}{in, digest, archiveSHA256}
	release, err := object[PluginRelease](ctx, c, "POST", nsPath(ns, "plugin-releases"), nil, body, 200)
	if err != nil {
		return nil, err
	}
	if release.Digest != digest || release.ArchiveSHA256 != archiveSHA256 {
		return nil, ErrProtocol
	}
	return release, nil
}

// These methods make the limits of the selected contract explicit. No HTTP
// request is possible for them in this profile.
func (*Client) GetPluginRelease(context.Context, string, string) (*PluginRelease, error) {
	return nil, ErrUnsupported
}
func (*Client) ListPluginReleases(context.Context, string) ([]PluginRelease, error) {
	return nil, ErrUnsupported
}
func (*Client) DeletePluginRelease(context.Context, string, string) error { return ErrUnsupported }
func (*Client) ImportGitPluginRelease(context.Context, string, GitPluginSource) (*PluginRelease, error) {
	return nil, ErrUnsupported
}
