package service

import (
	"time"

	"reliance/internal/build"
	"reliance/internal/format"
	"reliance/internal/scope"
	"reliance/internal/tabulate"
)

// The service is one command, so across all of its requests at most
// totals.workers worker processes of its profile exist at one time
// (interface section 7.3). A request runs workers only while no other
// request of the service runs them. One tabulation or scope build never
// starts more than totals.workers workers, so this keeps the limit, and no
// two requests can each hold a part of what the other needs.

// workerWait is how long a request waits for the workers of the service.
const workerWait = 60 * time.Second

// takeWorkers waits until no other request of the service runs workers,
// for at most the wait of the service. It gives the function that hands
// the workers back, or the refusal "service busy". A refused request has
// appended nothing.
func (s *Service) takeWorkers() (release func(), err error) {
	timer := time.NewTimer(s.workerWait)
	defer timer.Stop()
	select {
	case s.workers <- struct{}{}:
		return func() { <-s.workers }, nil
	case <-timer.C:
		return nil, refuseWith("service busy", "the workers of the service are in use; try again later")
	}
}

// tabulateArtifact tabulates an artifact source with the workers of the
// service.
func (s *Service) tabulateArtifact(sc *scope.Function, source []byte) (at, record format.Value, prob *tabulate.Problem, err error) {
	release, err := s.takeWorkers()
	if err != nil {
		return format.Value{}, format.Value{}, nil, err
	}
	defer release()
	return tabulate.Tabulate(ctx(), s.cfg.Start, s.cfg.Profile, s.cfg.Gate, sc, source)
}

// buildTables builds the tables of a candidate with the workers of the
// service.
func (s *Service) buildTables(sc *scope.Function, src *tabulate.AgreementSource, srcHash string,
	module []byte) (tables, record format.Value, prob *tabulate.Problem, err error) {
	release, err := s.takeWorkers()
	if err != nil {
		return format.Value{}, format.Value{}, nil, err
	}
	defer release()
	return tabulate.BuildTables(ctx(), s.cfg.Start, s.cfg.Profile, s.cfg.Gate, sc, src, srcHash, module)
}

// buildScope builds a scope with the workers of the service. A scope source
// without a filter starts no worker, so its build does not wait.
func (s *Service) buildScope(in build.Inputs) (*build.Result, *build.Problem, error) {
	if in.Source != nil && in.Source.Filter() != "" {
		release, err := s.takeWorkers()
		if err != nil {
			return nil, nil, err
		}
		defer release()
	}
	return build.Build(ctx(), in)
}
