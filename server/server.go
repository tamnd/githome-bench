// Package server stands up a faithful in-process Githome server for a benchmark
// run. It wires the same REST surface, git transport, and domain services the
// real binary mounts, over a store and a git store the caller has already opened
// and seeded, so the latency a run measures is the latency the deployed server
// would show and not an artifact of a stubbed-out handler. The store and git
// store are the caller's: the benchmark seeds the corpus into them through the
// githome realworld package, then hands them here to be served.
package server

import (
	"context"
	"net/http/httptest"
	"net/url"
	"time"

	"github.com/go-mizu/mizu"

	"github.com/tamnd/githome/api/rest"
	"github.com/tamnd/githome/auth"
	"github.com/tamnd/githome/config"
	"github.com/tamnd/githome/domain"
	"github.com/tamnd/githome/git"
	"github.com/tamnd/githome/gittransport"
	"github.com/tamnd/githome/nodeid"
	"github.com/tamnd/githome/presenter"
	"github.com/tamnd/githome/store"
)

const baseURL = "https://git.bench.internal"

// Server is a running in-process Githome over an httptest listener. URL is the
// base to fire requests at; Store and Git are the same handles the caller seeded,
// exposed so a test can resolve the ids it needs to address. Close shuts the
// listener and the auth service down.
type Server struct {
	URL   string
	Store *store.Store
	Git   *git.Store
	auth  *auth.Service
	http  *httptest.Server
}

// New wires the REST API and git transport over st and gitStore and starts an
// httptest server in front of them. The configuration matches the contract-test
// configuration the githome suite uses, so the surface behaves the same way it
// does under those tests, just over a real corpus. The store and git store must
// already be open and migrated; New does not seed.
func New(st *store.Store, gitStore *git.Store) *Server {
	cfg := benchConfig()
	authSvc := auth.NewService(st, baseURL)

	repoSvc := domain.NewRepoService(st, gitStore)
	issueSvc := domain.NewIssueService(st, repoSvc)
	pullSvc := domain.NewPRService(st, repoSvc, issueSvc, gitStore)
	reviewSvc := domain.NewReviewService(st, repoSvc, pullSvc, issueSvc, gitStore)
	checksSvc := domain.NewChecksService(st, repoSvc, issueSvc, gitStore)
	searchSvc := domain.NewSearchService(st, repoSvc, issueSvc, gitStore)

	root := mizu.NewRouter()
	rest.Mount(root, rest.Deps{
		Config:     cfg,
		Ready:      st,
		Auth:       authSvc,
		Users:      domain.NewUserService(st),
		Repos:      repoSvc,
		Issues:     issueSvc,
		Pulls:      pullSvc,
		Reviews:    reviewSvc,
		Checks:     checksSvc,
		Search:     searchSvc,
		URLs:       presenter.NewURLBuilder(cfg.URLs),
		NodeFormat: nodeid.FormatNew,
	})
	gittransport.Mount(root, &gittransport.Service{
		Repos: repoSvc,
		Git:   gitStore,
		Pulls: pullSvc,
		Auth:  authSvc,
	})

	httpSrv := httptest.NewServer(root)
	return &Server{URL: httpSrv.URL, Store: st, Git: gitStore, auth: authSvc, http: httpSrv}
}

// MintToken issues a classic personal access token for the user with the given
// pk and returns the raw token string, for the write operations a replay fires.
// It is the same path the device-flow login lands on, so a request bearing the
// token authenticates exactly as a real client's would.
func (s *Server) MintToken(ctx context.Context, userPK int64) (string, error) {
	g, err := auth.GenerateToken(auth.PrefixClassicPAT)
	if err != nil {
		return "", err
	}
	hash := g.Hash
	if err := s.Store.InsertToken(ctx, &store.TokenRow{
		UserPK:      &userPK,
		TokenHash:   hash[:],
		TokenPrefix: auth.PrefixClassicPAT,
		LastEight:   g.Last8,
		Kind:        "pat",
		Scopes:      "repo",
	}); err != nil {
		return "", err
	}
	return g.Plaintext, nil
}

// Close shuts the listener and the auth service down. It is safe to call once
// after a run completes.
func (s *Server) Close() {
	s.http.Close()
	s.auth.Close()
}

// benchConfig is the resolved configuration the in-process server runs under. It
// mirrors the githome contract-test configuration: generous rate limits so the
// load harness is never throttled by the limiter (the benchmark measures the
// read path, not the limiter), and the internal base URLs the presenter renders
// links against.
func benchConfig() config.Config {
	cfg := config.Config{
		RateLimit: config.RateLimit{
			AuthedPerHour: 1 << 30,
			AnonPerHour:   1 << 30,
			GraphQLPoints: 1 << 30,
			SearchPerMin:  1 << 30,
			Window:        time.Hour,
		},
	}
	cfg.URLs = config.URLs{
		API:     mustURL(baseURL + "/api/v3"),
		HTML:    mustURL(baseURL),
		GraphQL: mustURL(baseURL + "/api/graphql"),
		SSHHost: "git.bench.internal",
		SSHPort: 22,
	}
	return cfg
}

// mustURL parses a base URL that is a compile-time constant of this package, so
// a parse error is a programming error in this file, not a runtime condition.
func mustURL(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		panic("benchmark server: bad base URL " + s + ": " + err.Error())
	}
	return u
}
