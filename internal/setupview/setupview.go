// Package setupview is what a setup shows of itself while it runs: the page
// with its steps, and the steps in the form the endpoint beside the page
// tells them. Two programs show a setup: geosetup, at an address it is given
// for that, and geoserver, which sets its own data folder up when it lacks
// something and shows that at every address of the site meanwhile.
package setupview

import (
	_ "embed"

	"portfolio/internal/api"
	"portfolio/internal/geo/setup"
)

// HTML is the page: its steps are read from GET /v1/setup/steps, every
// second. The file needs nothing but itself, not even the stylesheet of the
// site, because it is also served by a program that has no site.
//
//go:embed setup.html
var HTML []byte

// Steps returns what api.RegisterSetup and api.RegisterInstalling ask for:
// the steps of a setup as they are at the moment of each request.
func Steps(progress *setup.Progress) func() []api.Step {
	return func() []api.Step {
		now := progress.Steps()
		steps := make([]api.Step, len(now))
		for i, step := range now {
			steps[i] = api.Step(step)
		}
		return steps
	}
}
