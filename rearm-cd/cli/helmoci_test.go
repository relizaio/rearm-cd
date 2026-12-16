package cli

import (
	"strings"
	"testing"
)

// A chart is OCI unless its address asks for a classic repository (an explicit
// http(s):// scheme or a Harbor /chartrepo/ path): every deployment comes from a
// BOM component whose media type is the OCI Helm chart config. The previous
// hostname allowlist sent any unlisted registry to the classic branch, which runs
// `helm repo add` + index.yaml and gets a 403 from an OCI-only registry.
func TestHelmOciDetection(t *testing.T) {
	cases := []struct {
		name       string
		artUri     string
		wantUseOci bool
		wantOciUri string
	}{
		{
			name:       "rearmhq registry is OCI",
			artUri:     "registry.rearmhq.com/card-shuffle/mafia",
			wantUseOci: true,
			wantOciUri: "oci://registry.rearmhq.com/card-shuffle/mafia",
		},
		{
			name:       "relizahub registry is OCI",
			artUri:     "registry.test.relizahub.com/a98e122c-public/mafia",
			wantUseOci: true,
			wantOciUri: "oci://registry.test.relizahub.com/a98e122c-public/mafia",
		},
		{
			name:       "explicit oci scheme wins",
			artUri:     "oci://registry.example.com/charts/mafia",
			wantUseOci: true,
			wantOciUri: "oci://registry.example.com/charts/mafia",
		},
		{
			name:       "harbor chartrepo path stays a classic repo",
			artUri:     "registry.rearmhq.com/chartrepo/library/mafia",
			wantUseOci: false,
		},
		{
			name:       "any other registry is OCI too, no allowlist",
			artUri:     "charts.example.com/team/mafia",
			wantUseOci: true,
			wantOciUri: "oci://charts.example.com/team/mafia",
		},
		{
			name:       "rearmhq dtrack5 chart (scully-rearm-cd 403) is OCI",
			artUri:     "registry.rearmhq.com/library/dtrack5",
			wantUseOci: true,
			wantOciUri: "oci://registry.rearmhq.com/library/dtrack5",
		},
		{
			name:       "explicit https scheme stays a classic repo",
			artUri:     "https://charts.example.com/mafia",
			wantUseOci: false,
		},
		{
			name:       "explicit http scheme stays a classic repo",
			artUri:     "http://charts.example.com/mafia",
			wantUseOci: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rd := &RearmDeployment{ArtUri: uncheckedAddress(tc.artUri)}
			got := GetHelmRepoInfoFromDeployment(rd)
			if got.UseOci != tc.wantUseOci {
				t.Fatalf("UseOci = %v, want %v (artUri %q)", got.UseOci, tc.wantUseOci, tc.artUri)
			}
			if tc.wantUseOci && got.OciUri != tc.wantOciUri {
				t.Errorf("OciUri = %q, want %q", got.OciUri, tc.wantOciUri)
			}
			if !tc.wantUseOci && !strings.HasPrefix(got.RepoUri, "https://") && !strings.HasPrefix(got.RepoUri, "http://") {
				t.Errorf("classic repo should keep or get an http(s):// scheme, got %q", got.RepoUri)
			}
		})
	}
}

// The transport fallback in DownloadHelmChart retries a failed download on the
// other transport, so both references must be derivable regardless of which
// transport detection picked. These helpers are where that derivation lives.
func TestHelmTransportRefs(t *testing.T) {
	t.Run("oci ref derived for a classic-detected repo", func(t *testing.T) {
		// An explicit https:// scheme selects the classic transport, so UseOci=false
		// and OciUri is unset. The OCI fallback still needs a usable reference.
		rd := &RearmDeployment{ArtUri: uncheckedAddress("https://charts.example.com/mafia")}
		hri := GetHelmRepoInfoFromDeployment(rd)
		if hri.UseOci {
			t.Fatalf("precondition: expected classic detection for %q", rd.ArtUri)
		}
		if got, want := hri.ociRef(), "oci://charts.example.com/mafia"; got != want {
			t.Errorf("ociRef() = %q, want %q", got, want)
		}
	})

	t.Run("explicit oci uri wins", func(t *testing.T) {
		rd := &RearmDeployment{ArtUri: uncheckedAddress("oci://registry.example.com/charts/mafia")}
		hri := GetHelmRepoInfoFromDeployment(rd)
		if got, want := hri.ociRef(), "oci://registry.example.com/charts/mafia"; got != want {
			t.Errorf("ociRef() = %q, want %q", got, want)
		}
	})

	t.Run("classic uri rebuilt for an oci-detected repo", func(t *testing.T) {
		// For an OCI-detected chart RepoUri carries the oci:// scheme, so the
		// classic fallback must rebuild https:// from the host rather than pass
		// RepoUri to `helm repo add` verbatim.
		rd := &RearmDeployment{ArtUri: uncheckedAddress("registry.rearmhq.com/card-shuffle/mafia")}
		hri := GetHelmRepoInfoFromDeployment(rd)
		if !hri.UseOci {
			t.Fatalf("precondition: expected OCI detection for %q", rd.ArtUri)
		}
		if got, want := hri.classicRepoUri(), "https://registry.rearmhq.com/card-shuffle"; got != want {
			t.Errorf("classicRepoUri() = %q, want %q", got, want)
		}
	})

	t.Run("bare-host classic repo falls back to its https repository", func(t *testing.T) {
		// A classic repository recorded without a scheme is detected as OCI. The
		// fallback must reach the repository itself, path included.
		rd := &RearmDeployment{ArtUri: uncheckedAddress("helm.traefik.io/traefik/traefik")}
		hri := GetHelmRepoInfoFromDeployment(rd)
		if !hri.UseOci {
			t.Fatalf("precondition: expected OCI detection for %q", rd.ArtUri)
		}
		if got, want := hri.classicRepoUri(), "https://helm.traefik.io/traefik"; got != want {
			t.Errorf("classicRepoUri() = %q, want %q", got, want)
		}
	})

	t.Run("explicit http repo stays on http", func(t *testing.T) {
		rd := &RearmDeployment{ArtUri: uncheckedAddress("http://charts.internal.example/repo/mafia")}
		hri := GetHelmRepoInfoFromDeployment(rd)
		if hri.UseOci {
			t.Fatalf("precondition: expected classic detection for %q", rd.ArtUri)
		}
		if got, want := hri.classicRepoUri(), "http://charts.internal.example/repo"; got != want {
			t.Errorf("classicRepoUri() = %q, want %q", got, want)
		}
	})
}
