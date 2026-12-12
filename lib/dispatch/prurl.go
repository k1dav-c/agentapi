package dispatch

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// checkPRURL reports why raw isn't the web page of a pull request of
// repo (owner/name) on GitHub's web host web (https://github.com, or a
// GitHub Enterprise server's): https://<host>/<owner>/<name>/pull/<n>.
// The hub's page renders a job's pr_url as a link, so anything else, a
// javascript: URL or another site, stays out.
func checkPRURL(web, repo, raw string) error {
	base, err := url.Parse(web)
	if err != nil {
		return fmt.Errorf("GitHub's web URL %q isn't valid: %w", web, err)
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return errors.New("not a URL")
	case u.Scheme != "https":
		return errors.New("not an https:// URL")
	case u.User != nil:
		return errors.New("it carries credentials")
	case !strings.EqualFold(u.Host, base.Host):
		return fmt.Errorf("its host isn't %s", base.Host)
	case u.RawQuery != "" || u.Fragment != "" || u.Opaque != "":
		return errors.New("it has a query or fragment")
	}
	prefix := strings.TrimSuffix(base.Path, "/") + "/"
	rest, ok := strings.CutPrefix(u.Path, prefix)
	parts := strings.Split(strings.TrimSuffix(rest, "/"), "/")
	if !ok || len(parts) != 4 || !strings.EqualFold(parts[0]+"/"+parts[1], repo) || parts[2] != "pull" {
		return fmt.Errorf("its path isn't %s%s/pull/<number>", prefix, repo)
	}
	if n, err := strconv.Atoi(parts[3]); err != nil || n <= 0 || parts[3] != strconv.Itoa(n) {
		return errors.New("its pull request number isn't a number")
	}
	return nil
}
