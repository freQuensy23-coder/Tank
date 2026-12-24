package decision1

import (
	"net/url"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

const (
	resourceHosts = ".services.ai.azure.com"
	decisionPath  = "/providers/microsoft/v1/systemone"
)

func decisionURL(resource string) (string, error) {
	resource = strings.TrimRight(resource, "/")
	u, err := url.Parse(resource)
	if err != nil || u.Scheme != "https" || !strings.HasSuffix(strings.ToLower(u.Hostname()), resourceHosts) ||
		hasUser(u.User) || u.Port() != "" && u.Port() != "443" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fault.Value("Foundry endpoint must be an HTTPS Azure resource origin")
	}
	return resource + decisionPath, nil
}

func hasUser(user *url.Userinfo) bool {
	password, _ := user.Password()
	return user.Username() != "" || password != ""
}

func checkDeployment(name string) error {
	if pytext.Strip(name) == "" {
		return fault.Value("Foundry requires a nonempty Decision-1 deployment name")
	}
	return nil
}
