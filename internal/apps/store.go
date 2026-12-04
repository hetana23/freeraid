package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The app store: LinuxServer's public list of images with their ports,
// folders and variables, plus Docker Hub's search for everything else.

// Replaced in tests.
var (
	StoreURL  = "https://api.linuxserver.io/api/v1/images?include_config=true&include_deprecated=false"
	SearchURL = "https://hub.docker.com/v2/search/repositories/"
)

var storeClient = &http.Client{Timeout: 30 * time.Second}

// StoreApp is one app of the list, in the list's own words.
type StoreApp struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Category     string `json:"category"`
	ProjectURL   string `json:"project_url"`
	Logo         string `json:"project_logo"`
	MonthlyPulls int64  `json:"monthly_pulls"`
	Deprecated   bool   `json:"deprecated"`
	Tags         []struct {
		Tag  string `json:"tag"`
		Desc string `json:"desc"`
	} `json:"tags"`
	// Passed on as it is: the web form reads it (web/src/lib/store.ts).
	Config json.RawMessage `json:"config"`
}

var store struct {
	sync.Mutex
	at   time.Time
	apps []StoreApp
}

func getJSON(ctx context.Context, u string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "freeraid")
	resp, err := storeClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
}

// Store returns the list, read at most once a day. An old list is better
// than none.
func Store(ctx context.Context) ([]StoreApp, error) {
	store.Lock()
	defer store.Unlock()
	if store.apps != nil && time.Since(store.at) < 24*time.Hour {
		return store.apps, nil
	}
	var in struct {
		Data struct {
			Repositories struct {
				Apps []StoreApp `json:"linuxserver"`
			} `json:"repositories"`
		} `json:"data"`
	}
	err := getJSON(ctx, StoreURL, &in)
	l := slices.DeleteFunc(in.Data.Repositories.Apps, func(a StoreApp) bool { return a.Deprecated })
	if err != nil || len(l) == 0 {
		if store.apps != nil {
			return store.apps, nil
		}
		return nil, &RefusedError{Reason: "앱 목록을 받지 못했습니다. NAS 의 인터넷 연결을 확인하세요"}
	}
	store.apps, store.at = l, time.Now()
	return l, nil
}

// Found is a search result.
type Found struct {
	Image       string `json:"image"`
	Description string `json:"description"`
	Stars       int    `json:"stars"`
	Pulls       int64  `json:"pulls"`
	Official    bool   `json:"official"`
}

// Search asks Docker Hub.
func Search(ctx context.Context, query string) ([]Found, error) {
	var in struct {
		Results []struct {
			Name     string `json:"repo_name"`
			Desc     string `json:"short_description"`
			Stars    int    `json:"star_count"`
			Pulls    int64  `json:"pull_count"`
			Official bool   `json:"is_official"`
		} `json:"results"`
	}
	if err := getJSON(ctx, SearchURL+"?page_size=24&query="+url.QueryEscape(query), &in); err != nil {
		return nil, &RefusedError{Reason: "Docker Hub 에서 찾지 못했습니다. 잠시 뒤 다시 해 보세요"}
	}
	out := []Found{}
	for _, r := range in.Results {
		out = append(out, Found{Image: r.Name, Description: r.Desc, Stars: r.Stars, Pulls: r.Pulls, Official: r.Official})
	}
	return out, nil
}

// ImageNeeds is what an image says about itself.
type ImageNeeds struct {
	Ports   []string `json:"ports"` // "80/tcp"
	Folders []string `json:"folders"`
}

// Registries whose images can be looked at, and where their API is.
var registries = map[string]string{
	"docker.io": "registry-1.docker.io", "ghcr.io": "ghcr.io", "lscr.io": "ghcr.io", "quay.io": "quay.io",
}

var repoRE = regexp.MustCompile(`^[a-z0-9]+([._/-]+[a-z0-9]+)*$`)
var tagRE = regexp.MustCompile(`^\w[\w.-]{0,127}$`)

// Needs reads an image's ports and folders from its registry, without
// downloading the image.
func (m *Manager) Needs(ctx context.Context, ref string) (ImageNeeds, error) {
	out := ImageNeeds{Ports: []string{}, Folders: []string{}}
	repo, tag, ok := splitRef(ref)
	host, rest, hasHost := strings.Cut(repo, "/")
	if !hasHost || !strings.ContainsAny(host, ".:") {
		host, rest = "docker.io", repo
		if !hasHost {
			rest = "library/" + repo
		}
	}
	api := registries[host]
	if !ok || api == "" || !repoRE.MatchString(rest) || !tagRE.MatchString(tag) {
		return out, nil // unknown place: the user fills in the form
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	r := registry{base: "https://" + api + "/v2/" + rest, host: api}
	if api == ghcr {
		r.user, r.token = login(m.DockerConfigDir())
	}
	var man struct {
		Config struct {
			Digest string `json:"digest"`
		} `json:"config"`
		Manifests []struct {
			Digest   string `json:"digest"`
			Platform struct {
				Arch string `json:"architecture"`
				OS   string `json:"os"`
			} `json:"platform"`
		} `json:"manifests"`
	}
	if err := r.get(ctx, "/manifests/"+tag, &man); err != nil {
		return out, err
	}
	for _, x := range man.Manifests {
		if x.Platform.OS == "linux" && x.Platform.Arch == "amd64" {
			if err := r.get(ctx, "/manifests/"+x.Digest, &man); err != nil {
				return out, err
			}
			break
		}
	}
	var cfg struct {
		Config struct {
			Ports   map[string]any `json:"ExposedPorts"`
			Volumes map[string]any `json:"Volumes"`
		} `json:"config"`
	}
	if man.Config.Digest == "" {
		return out, nil
	}
	if err := r.get(ctx, "/blobs/"+man.Config.Digest, &cfg); err != nil {
		return out, err
	}
	for p := range cfg.Config.Ports {
		out.Ports = append(out.Ports, p)
	}
	slices.SortFunc(out.Ports, func(a, b string) int { return portNumber(a) - portNumber(b) })
	for v := range cfg.Config.Volumes {
		out.Folders = append(out.Folders, v)
	}
	slices.Sort(out.Folders)
	return out, nil
}

func portNumber(s string) int {
	n, _ := strconv.Atoi(strings.SplitN(s, "/", 2)[0])
	return n
}

type registry struct {
	base, host  string
	user, token string // a login, sent to the registry's own host only
	bearer      string
}

var challengeRE = regexp.MustCompile(`(\w+)="([^"]*)"`)

func (r *registry) get(ctx context.Context, path string, out any) error {
	for try := 0; ; try++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.base+path, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Accept", "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json, */*")
		if r.bearer != "" {
			req.Header.Set("Authorization", "Bearer "+r.bearer)
		}
		resp, err := storeClient.Do(req)
		if err != nil {
			return &RefusedError{Reason: "이미지 저장소에 연결하지 못했습니다. NAS 의 인터넷 연결을 확인하세요"}
		}
		if resp.StatusCode == http.StatusUnauthorized && try == 0 {
			ch := resp.Header.Get("WWW-Authenticate")
			resp.Body.Close()
			if err := r.login(ctx, ch); err != nil {
				return err
			}
			continue
		}
		defer resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusOK:
			return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
			return noSuchImage(r.host)
		}
		return fmt.Errorf("registry: %s", resp.Status)
	}
}

func noSuchImage(host string) error {
	s := "이 이미지를 찾지 못했습니다. 주소를 확인하세요"
	if host == ghcr {
		s += ". 비공개 이미지이면 Docker 설정에서 GitHub 에 로그인하세요"
	}
	return &RefusedError{Reason: s}
}

// login gets a pull token as the registry's challenge says.
func (r *registry) login(ctx context.Context, challenge string) error {
	p := map[string]string{}
	for _, kv := range challengeRE.FindAllStringSubmatch(challenge, -1) {
		p[kv[1]] = kv[2]
	}
	u, err := url.Parse(p["realm"])
	if err != nil || u.Scheme != "https" {
		return noSuchImage(r.host)
	}
	u.RawQuery = url.Values{"service": {p["service"]}, "scope": {p["scope"]}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	if r.user != "" && u.Host == r.host {
		req.SetBasicAuth(r.user, r.token)
	}
	resp, err := storeClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var t struct {
		Token string `json:"token"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&t) != nil || t.Token == "" {
		return noSuchImage(r.host)
	}
	r.bearer = t.Token
	return nil
}
