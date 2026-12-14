package worker

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

var ErrInsecureControlPlane = errors.New("insecure control plane URL")

func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func CheckControlPlaneURL(raw string, allowInsecureHTTP bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("%q is not a valid control plane URL", raw)
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		if allowInsecureHTTP || loopbackHost(u.Hostname()) {
			return nil
		}
		return fmt.Errorf("%w: %s uses plain http, which would send this worker's token unencrypted; use https, or pass --insecure-http if the network in between is trusted", ErrInsecureControlPlane, raw)
	}
	return fmt.Errorf("%q must start with https://", raw)
}
