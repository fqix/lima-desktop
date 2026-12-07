package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	// Where the releases of the app and of Lima are published.
	appRepository  = "fqix/lima-desktop"
	limaRepository = "lima-vm/lima"

	defaultUpdateBaseURL = "https://github.com"
	// envUpdateBaseURL replaces https://github.com as the place to look for releases: a mirror, or
	// a local server in tests.
	envUpdateBaseURL = "LIMA_DESKTOP_UPDATE_BASE_URL"

	updateCheckTimeout = 15 * time.Second
	// With automatic checks on, the app asks at most this often.
	updateCheckInterval = 24 * time.Hour
)

// Release tags look like v1.2.3 or v2.0.0-rc.1.
var releaseTagRE = regexp.MustCompile(`^v?([0-9]+(?:\.[0-9]+){1,2}(?:[-.][0-9A-Za-z.]+)?)$`)

// The version of the app in build/config.yml, as the release workflow writes it.
var configVersionRE = regexp.MustCompile(`(?m)^  version: "([^"]+)"`)

// AppVersion reads the version of the app from the content of build/config.yml, which is
// embedded in the binary. The release workflow writes the version of the tag into that file
// before it builds, so this is the version the binary was released as. It returns an empty
// string when the file has no version.
func AppVersion(buildConfig string) string {
	m := configVersionRE.FindStringSubmatch(buildConfig)
	if m == nil {
		return ""
	}
	return m[1]
}

// updateBaseURL returns where to look for releases.
func updateBaseURL() string {
	if base := strings.TrimRight(os.Getenv(envUpdateBaseURL), "/"); base != "" {
		return base
	}
	return defaultUpdateBaseURL
}

// releasePage returns the address of the page of a release.
func releasePage(base, repository, version string) string {
	return base + "/" + repository + "/releases/tag/v" + url.PathEscape(version)
}

// latestRelease returns the version of the latest release of a repository, without a leading v.
//
// It asks for <base>/<repository>/releases/latest and reads the tag from the address that
// answer redirects to. That is the same thing scripts/install.sh does: it needs no API, and so
// is not subject to the rate limit that GitHub puts on unauthenticated API calls.
func latestRelease(ctx context.Context, client *http.Client, base, repository string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, updateCheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/"+repository+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "lima-desktop")

	// The redirect is the answer; following it would only download the release page.
	noRedirect := *client
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := noRedirect.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", fmt.Errorf("look for the latest release of %s: %w", repository, ctxErr)
		}
		return "", fmt.Errorf("look for the latest release of %s: %w", repository, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))

	if resp.StatusCode < 300 || resp.StatusCode > 399 {
		return "", fmt.Errorf("look for the latest release of %s: unexpected status %s", repository, resp.Status)
	}
	location, err := resp.Location()
	if err != nil {
		return "", fmt.Errorf("look for the latest release of %s: %w", repository, err)
	}
	// A repository without releases redirects to its list of releases, which has no tag.
	_, tag, found := strings.Cut(location.Path, "/releases/tag/")
	if !found {
		return "", fmt.Errorf("%s has no release yet", repository)
	}
	m := releaseTagRE.FindStringSubmatch(tag)
	if m == nil {
		return "", errors.New("the latest release of " + repository + " has a tag that is not a version")
	}
	return m[1], nil
}
