package admincli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"go.mauve.xchunk.org/orbit/internal/settings"
)

var errAborted = errors.New("aborted")

// table prints rows with aligned columns.
func (c *call) table(rows ...[]string) {
	w := tabwriter.NewWriter(c.Out, 0, 0, 2, ' ', 0)
	for _, row := range rows {
		fmt.Fprintln(w, strings.Join(row, "\t"))
	}
	w.Flush()
}

// done reports a change that the server answers with no body.
func (c *call) done(format string, args ...any) {
	if !c.json {
		fmt.Fprintf(c.Out, format+"\n", args...)
	}
}

type badge struct {
	UserID      int64  `json:"user_id"`
	EmojiID     int64  `json:"emoji_id"`
	Description string `json:"description"`
}

func (c *call) badges(list ...badge) {
	rows := [][]string{{"USER", "EMOJI", "DESCRIPTION"}}
	for _, b := range list {
		rows = append(rows, []string{strconv.FormatInt(b.UserID, 10), strconv.FormatInt(b.EmojiID, 10), b.Description})
	}
	c.table(rows...)
}

func badgesList(c *call) error {
	var list []badge
	if printed, err := c.api(http.MethodGet, "/badges", nil, &list); printed || err != nil {
		return err
	}
	c.badges(list...)
	return nil
}

func badgesGet(c *call) error {
	var b badge
	if printed, err := c.api(http.MethodGet, "/badges/"+c.arg, nil, &b); printed || err != nil {
		return err
	}
	c.badges(b)
	return nil
}

func badgesSet(c *call) error {
	var b badge
	if !c.set["description"] {
		// PUT replaces the whole badge, so carry the description over.
		_, err := c.request(http.MethodGet, "/badges/"+c.arg, nil, &b)
		var e *serverError
		if err != nil && !(errors.As(err, &e) && e.code == "not_found") {
			return err
		}
		c.description = b.Description
	}
	body := map[string]any{"emoji_id": c.emoji, "description": c.description}
	if printed, err := c.api(http.MethodPut, "/badges/"+c.arg, body, &b); printed || err != nil {
		return err
	}
	c.badges(b)
	return nil
}

func badgesDelete(c *call) error {
	if _, err := c.api(http.MethodDelete, "/badges/"+c.arg, nil, nil); err != nil {
		return err
	}
	c.done("badge of %s deleted", c.arg)
	return nil
}

func (c *call) features(features map[string]settings.Switch) {
	var rows [][]string
	for _, id := range slices.Sorted(maps.Keys(features)) {
		f := features[id]
		state := "off"
		if f.Enabled {
			state = "on"
		}
		rows = append(rows, []string{id, state, versionRange(f), f.Note})
	}
	c.table(rows...)
}

func versionRange(f settings.Switch) string {
	switch {
	case f.MinVersionCode != nil && f.MaxVersionCode != nil:
		return fmt.Sprintf("versions %d to %d", *f.MinVersionCode, *f.MaxVersionCode)
	case f.MinVersionCode != nil:
		return fmt.Sprintf("versions ≥ %d", *f.MinVersionCode)
	case f.MaxVersionCode != nil:
		return fmt.Sprintf("versions ≤ %d", *f.MaxVersionCode)
	}
	return "all versions"
}

func featuresList(c *call) error {
	var resp struct {
		Features map[string]settings.Switch `json:"features"`
	}
	if printed, err := c.api(http.MethodGet, "/features", nil, &resp); printed || err != nil {
		return err
	}
	if len(resp.Features) == 0 {
		fmt.Fprintln(c.Out, "no switches, every feature is on")
		return nil
	}
	c.features(resp.Features)
	return nil
}

func featuresDisable(c *call) error {
	c.warnUnknownFeature()
	f := settings.Switch{Note: c.note}
	if c.set["min-version-code"] {
		f.MinVersionCode = &c.minCode
	}
	if c.set["max-version-code"] {
		f.MaxVersionCode = &c.maxCode
	}
	var saved settings.Switch
	if printed, err := c.api(http.MethodPut, "/features/"+url.PathEscape(c.arg), f, &saved); printed || err != nil {
		return err
	}
	c.features(map[string]settings.Switch{c.arg: saved})
	return nil
}

func featuresEnable(c *call) error {
	c.warnUnknownFeature()
	if _, err := c.api(http.MethodDelete, "/features/"+url.PathEscape(c.arg), nil, nil); err != nil {
		return err
	}
	c.done("%s  on  all versions", c.arg)
	return nil
}

func (c *call) warnUnknownFeature() {
	if !slices.Contains(settings.FeatureIDs, c.arg) {
		fmt.Fprintf(c.Err, "warning: %q is not in the feature registry\n", c.arg)
	}
}

func (c *call) versions(v settings.ClientVersions) {
	show := func(v *settings.Version) string {
		if v == nil {
			return "none"
		}
		return fmt.Sprintf("%s (%d)", v.Name, v.Code)
	}
	c.table(
		[]string{"recommended", show(v.Recommended)},
		[]string{"minimum", show(v.Minimum)},
		[]string{"release_url", v.ReleaseURL},
	)
}

func versionsShow(c *call) error {
	var v settings.ClientVersions
	if printed, err := c.api(http.MethodGet, "/client-versions", nil, &v); printed || err != nil {
		return err
	}
	c.versions(v)
	return nil
}

func versionsSet(c *call) error {
	v := settings.ClientVersions{ReleaseURL: c.releaseURL}
	var err error
	if v.Recommended, err = c.version("recommended", c.recommended); err != nil {
		return err
	}
	if v.Minimum, err = c.version("minimum", c.minimum); err != nil {
		return err
	}
	var saved settings.ClientVersions
	if printed, err := c.api(http.MethodPut, "/client-versions", v, &saved); printed || err != nil {
		return err
	}
	c.versions(saved)
	return nil
}

// version parses a <code>:<name> flag, or returns nil if it was not given.
func (c *call) version(name, value string) (*settings.Version, error) {
	if !c.set[name] {
		return nil, nil
	}
	code, label, _ := strings.Cut(value, ":")
	n, err := strconv.ParseInt(code, 10, 64)
	if err != nil || label == "" {
		return nil, usageError(fmt.Sprintf("--%s must look like 10200:1.0.0", name))
	}
	return &settings.Version{Code: n, Name: label}, nil
}

// fields prints a JSON object as name and value lines. New modules show up
// here without a CLI change.
func (c *call) fields(object map[string]json.RawMessage) {
	var rows [][]string
	for _, name := range slices.Sorted(maps.Keys(object)) {
		value := string(object[name])
		if value == "null" {
			value = "none"
		}
		rows = append(rows, []string{name, value})
	}
	c.table(rows...)
}

func usersShow(c *call) error {
	var user map[string]json.RawMessage
	if printed, err := c.api(http.MethodGet, "/users/"+c.arg, nil, &user); printed || err != nil {
		return err
	}
	c.fields(user)
	return nil
}

func usersDelete(c *call) error {
	if !c.yes {
		fmt.Fprintf(c.Err, "Delete everything Orbit holds about user %s? This cannot be undone. [y/N] ", c.arg)
		answer, _ := bufio.NewReader(c.In).ReadBytes('\n')
		if a := string(bytes.ToLower(bytes.TrimSpace(answer))); a != "y" && a != "yes" {
			return errAborted
		}
	}
	if _, err := c.api(http.MethodDelete, "/users/"+c.arg, nil, nil); err != nil {
		return err
	}
	c.done("user %s deleted", c.arg)
	return nil
}

func stats(c *call) error {
	var totals map[string]json.RawMessage
	if printed, err := c.api(http.MethodGet, "/stats", nil, &totals); printed || err != nil {
		return err
	}
	c.fields(totals)
	return nil
}
