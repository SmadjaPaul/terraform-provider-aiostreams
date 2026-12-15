// Package journey runs the onboarding journey of a synthetic AIOStreams
// account: the creation of the account, the login, the family picker and the
// playback entry point the television uses.
//
// The journey never uses a real account: the caller supplies a synthetic
// password and a synthetic family document. The provider never calls DELETE,
// so the synthetic account stays on the instance that ran the journey: the
// instance must be disposable, or the account must be removed natively.
package journey

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/SmadjaPaul/terraform-provider-aiostreams/internal/aiostreams"
)

// Status is the outcome of one step of the journey.
type Status string

const (
	// PASS means the step reached the result it proves, FAIL that it did not.
	PASS Status = "PASS"
	FAIL Status = "FAIL"
)

// Result is the outcome of one step. Its detail names the defect and never
// holds a secret.
type Result struct {
	Step   string
	Status Status
	Detail string
}

// Step is one step of the journey.
type Step struct {
	Name string
	Run  func(ctx context.Context) error
}

// Run executes every step of the journey and reports one result per step. A
// failing step does not stop the journey: the report shows the first step
// that breaks and the steps that still hold.
func Run(ctx context.Context, steps []Step) []Result {
	results := make([]Result, 0, len(steps))
	for _, step := range steps {
		result := Result{Step: step.Name, Status: PASS}
		if err := step.Run(ctx); err != nil {
			result.Status = FAIL
			result.Detail = err.Error()
		}
		results = append(results, result)
	}
	return results
}

// Plan describes the synthetic family the journey onboards.
type Plan struct {
	Password string
	Document json.RawMessage
	Persona  string
	PIN      string
	Title    string
}

// Steps returns the steps of the non-admin journey: the onboarding of the
// synthetic account, the login, the family picker and the playback entry
// point of the television.
func Steps(api *aiostreams.Client, plan Plan) []Step {
	var (
		uuid     string
		document json.RawMessage
	)
	return []Step{
		{Name: "onboarding/account", Run: func(ctx context.Context) error {
			created, err := api.Create(ctx, plan.Password, plan.Document)
			if err != nil {
				return fmt.Errorf("the synthetic account is refused: %w", err)
			}
			if created.UUID == "" {
				return errors.New("the synthetic account has no identifier")
			}
			uuid = created.UUID
			return nil
		}},
		{Name: "onboarding/login", Run: func(ctx context.Context) error {
			raw, err := api.Get(ctx, aiostreams.Credentials{UUID: uuid, Password: plan.Password})
			if err != nil {
				return fmt.Errorf("the synthetic account cannot log in: %w", err)
			}
			var value map[string]any
			if err := json.Unmarshal(raw, &value); err != nil || value == nil {
				return errors.New("the login does not return a configuration document")
			}
			document = raw
			// The login must be the only way in: a wrong password is refused.
			if _, err := api.Get(ctx, aiostreams.Credentials{UUID: uuid, Password: plan.Password + "-wrong"}); err == nil {
				return errors.New("the login accepts a wrong password")
			}
			return nil
		}},
		{Name: "profiles/family-picker", Run: func(ctx context.Context) error {
			return checkPicker(document, plan)
		}},
		{Name: "playback/television", Run: func(ctx context.Context) error {
			result, err := api.Search(ctx, aiostreams.Credentials{UUID: uuid, Password: plan.Password}, "movie", plan.Title)
			if err != nil {
				return fmt.Errorf("the playback entry point refuses the synthetic account: %w", err)
			}
			if result.Results == nil || result.Errors == nil {
				return errors.New("the playback entry point does not return the result contract")
			}
			return nil
		}},
	}
}

// checkPicker verifies the family picker of the non-admin journey: the
// primary profile, and the non-admin persona offered to the household with a
// PIN the document never exposes in clear.
func checkPicker(document json.RawMessage, plan Plan) error {
	var value struct {
		Jellyfin struct {
			Primary  map[string]any   `json:"primary"`
			Personas []map[string]any `json:"personas"`
		} `json:"jellyfin"`
	}
	if err := json.Unmarshal(document, &value); err != nil {
		return errors.New("the configuration document cannot be read")
	}
	if len(value.Jellyfin.Primary) == 0 {
		return errors.New("the family picker has no primary profile")
	}
	for _, persona := range value.Jellyfin.Personas {
		if persona["id"] != plan.Persona {
			continue
		}
		if hidden, _ := persona["hidden"].(bool); hidden {
			return errors.New("the non-admin persona is hidden from the family picker")
		}
		lock, _ := persona["lock"].(string)
		if lock == "" {
			return errors.New("the non-admin persona has no PIN")
		}
		if lock == plan.PIN {
			return errors.New("the non-admin persona exposes its clear PIN")
		}
		return nil
	}
	return fmt.Errorf("the family picker does not offer the %q persona", plan.Persona)
}
