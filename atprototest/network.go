// Package atprototest provides testing helpers for code that talks to an AT Protocol network.
package atprototest

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bluesky-social/indigo/atproto/identity"
	"github.com/bluesky-social/indigo/atproto/syntax"
	"maragu.dev/errors"
)

// Network is the local AT Protocol network from the repository's compose file: a PLC directory, and a PDS behind a
// TLS proxy.
type Network struct {
	// PLCURL of the PLC directory.
	PLCURL string
	// PDSURL of the PDS, which is also its OAuth issuer. Only Client can reach it.
	PDSURL string
	// Client trusts the network's certificates, and sends requests for .localhost and .test hosts to the network,
	// whatever port and address they have elsewhere.
	Client *http.Client
	// Address on the loopback interface where the network takes HTTPS requests for all .localhost and .test hosts. It's
	// for clients that can't use Client, such as a browser.
	Address string
}

// NewDirectory that resolves identities on the network. It looks up handles over HTTPS only, because no DNS server
// knows them, and it doesn't cache.
func (n *Network) NewDirectory() identity.Directory {
	dir := identity.NewBaseDirectory(
		identity.WithPLCURL(n.PLCURL),
		identity.WithHTTPClient(n.Client),
		identity.WithPLCClient(n.Client),
	)
	dir.SkipDNSDomainSuffixes = []string{".test"}
	return dir
}

// ports on the loopback interface that a network is published at.
type ports struct {
	http  int
	https int
}

// NewNetwork for testing, which is the running local network. Tests share it, so they get isolation from accounts of
// their own, from [Network.CreateAccount].
//
// The test is skipped in short mode, and fails if the network isn't running.
func NewNetwork(t *testing.T) *Network {
	t.Helper()

	if testing.Short() {
		t.Skip("skipping test that needs the local test network")
	}

	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}

	n, err := connect(t.Context(), candidates(root)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(n.Client.CloseIdleConnections)
	return n
}

// Account on the network's PDS.
type Account struct {
	DID      syntax.DID
	Handle   syntax.Handle
	Password string
}

// CreateAccount with a random handle.
func (n *Network) CreateAccount(t *testing.T) Account {
	t.Helper()

	// The PDS allows at most 18 characters before the .test suffix.
	handle := "test-" + strings.ToLower(rand.Text()[:13]) + ".test"
	password := rand.Text()

	body, err := json.Marshal(map[string]string{
		"email":    handle + "@example.com",
		"handle":   handle,
		"password": password,
	})
	if err != nil {
		t.Fatal(err)
	}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, n.PDSURL+"/xrpc/com.atproto.server.createAccount", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")

	resBody, err := do(n.Client, req)
	if err != nil {
		t.Fatal("error creating account: ", err)
	}

	var account struct {
		DID    syntax.DID    `json:"did"`
		Handle syntax.Handle `json:"handle"`
	}
	if err := json.Unmarshal(resBody, &account); err != nil {
		t.Fatal("error creating account: ", err)
	}

	return Account{DID: account.DID, Handle: account.Handle, Password: password}
}

// candidates for the ports of the network in the given repository root, in the order to try them.
func candidates(root string) []ports {
	candidates := []ports{{http: hashPort(root, "testnet-http"), https: hashPort(root, "testnet-https")}}
	// The defaults in the compose file are the same in every checkout, so another checkout's network can be there,
	// except on a CI machine, which has only one checkout.
	if os.Getenv("CI") == "true" {
		candidates = append(candidates, ports{http: 31080, https: 31443})
	}
	return candidates
}

// hashPort for the given name in the given directory, from a hash of the directory and the name.
// The hash is the POSIX cksum checksum, so a shell gets the same port from
// printf '%s' "$dir/$name" | cksum | awk '{ print 20000 + $1 % 10000 }'.
func hashPort(dir, name string) int {
	b := []byte(dir + "/" + name)

	// cksum appends the length to the data, least significant byte first, without trailing zero bytes.
	for n := len(b); n > 0; n >>= 8 {
		b = append(b, byte(n))
	}

	var crc uint32
	for _, c := range b {
		crc ^= uint32(c) << 24
		for range 8 {
			if crc&0x80000000 != 0 {
				crc = crc<<1 ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
	}

	return 20000 + int(^crc%10000)
}

// connect to the first network that listens on one of the given choices of ports, and check its health.
func connect(ctx context.Context, choices ...ports) (*Network, error) {
	for _, p := range choices {
		n, err := connectTo(ctx, p)
		if errors.Is(err, syscall.ECONNREFUSED) {
			continue
		}
		if err != nil {
			return nil, errors.Wrap(err, "the local test network isn't healthy, start it with: make testnet-up")
		}
		return n, nil
	}
	return nil, errors.New("the local test network isn't running, start it with: make testnet-up")
}

func connectTo(ctx context.Context, p ports) (*Network, error) {
	plcURL := fmt.Sprint("http://127.0.0.1:", p.http)

	// Every start of the network makes a new certificate authority, so get the current one from the network itself.
	rootCertificate, err := get(ctx, &http.Client{Timeout: 30 * time.Second}, plcURL+"/root.crt")
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(rootCertificate) {
		return nil, errors.Newf("no certificate at %v/root.crt", plcURL)
	}

	address := fmt.Sprint("127.0.0.1:", p.https)
	n := &Network{
		PLCURL:  plcURL,
		PDSURL:  "https://pds.localhost",
		Client:  newClient(roots, address),
		Address: address,
	}
	for _, url := range []string{n.PLCURL + "/_health", n.PDSURL + "/xrpc/_health"} {
		if _, err := get(ctx, n.Client, url); err != nil {
			return nil, err
		}
	}
	return n, nil
}

// newClient that trusts only the given certificates, and dials the given address for .localhost and .test hosts.
func newClient(roots *x509.CertPool, address string) *http.Client {
	var dialer net.Dialer
	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				host, _, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				if strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".test") {
					addr = address
				}
				return dialer.DialContext(ctx, network, addr)
			},
			TLSClientConfig: &tls.Config{RootCAs: roots},
		},
	}
}

func get(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	return do(client, req)
}

// do the request and return the response body, or an error if the status isn't 200.
func do(client *http.Client, req *http.Request) ([]byte, error) {
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()

	body, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, errors.Wrap(err, "error reading response from %v", req.URL)
	}
	if res.StatusCode != http.StatusOK {
		return nil, errors.Newf("%v answered %v: %s", req.URL, res.Status, body)
	}
	return body, nil
}

// repositoryRoot is the nearest directory with a go.mod file, from the working directory and up.
func repositoryRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", errors.Wrap(err, "error getting working directory")
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("no go.mod file in the working directory or above")
		}
		dir = parent
	}
}
