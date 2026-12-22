// SPDX-FileCopyrightText: 2026 ООО «Облачные технологии» (Cloud.ru)
// SPDX-License-Identifier: Apache-2.0

package login

import (
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/cloud-ru/evo-cmcp/internal/auth"
	"github.com/cloud-ru/evo-cmcp/internal/config"
	clierrors "github.com/cloud-ru/evo-cmcp/internal/errors"
	"github.com/cloud-ru/evo-cmcp/internal/i18n"
	"github.com/cloud-ru/evo-cmcp/internal/product"
)

// The pages of the loopback (the design V3 of 11.11, the designers'
// package v2): no script, nothing from another site; the theme follows the
// system's; the choice shows in the plan by CSS alone.
//
//go:embed pages.html
var pagesHTML string

var pages = template.Must(template.New("pages").Parse(pagesHTML))

// page is a template of pages.html and its data.
type page struct {
	name string
	data any
}

// head is what every page has.
type head struct {
	Lang, Title, Heading, Product string
	Rules                         template.CSS
	User                          string
	Until                         string
}

func newHead(title string) head {
	return head{Lang: i18n.Lang(), Title: title, Product: product.PageName}
}

// signed is the page with the person's name in its header.
func (p page) signed(user string) page {
	switch d := p.data.(type) {
	case resultData:
		d.User = user
		p.data = d
	case consentData:
		d.User = user
		p.data = d
	}
	return p
}

func writePage(w http.ResponseWriter, code int, p page) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// The pages load nothing of another origin: no script; the fonts are the
	// loopback's own (/fonts/, embedded).
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; font-src 'self'; form-action 'self'; frame-ancestors 'none'")
	w.Header().Set("X-Frame-Options", "DENY")
	w.WriteHeader(code)
	_ = pages.ExecuteTemplate(w, p.name, p.data)
}

type part struct {
	Text string
	Bold bool
}

func bold(s string) part  { return part{Text: s, Bold: true} }
func plain(s string) part { return part{Text: s} }

// mark is the i-th place of a value in a text: a text is made with marks
// and filled with parts, so that the template sets the names in bold.
func mark(i int) string { return "\x00" + string(rune('a'+i)) }

// fill cuts a text made with marks and puts the i-th part at mark(i),
// wherever the language put it.
func fill(text string, values ...part) []part {
	var out []part
	for {
		at, n := -1, 0
		for i := range values {
			if j := strings.Index(text, mark(i)); j >= 0 && (at < 0 || j < at) {
				at, n = j, i
			}
		}
		if at < 0 {
			break
		}
		if at > 0 {
			out = append(out, plain(text[:at]))
		}
		if values[n].Text != "" {
			out = append(out, values[n])
		}
		text = text[at+len(mark(n)):]
	}
	if text != "" {
		out = append(out, plain(text))
	}
	return out
}

// cut is a text with marks, cut at them: the page puts its choices there.
func cut(text string, marks ...string) []string {
	var out []string
	for _, m := range marks {
		before, after, _ := strings.Cut(text, m)
		out = append(out, before)
		text = after
	}
	return append(out, text)
}

// hint is a «?» with its tooltip; ID ties the two for a screen reader.
// AltText, when set, replaces Text via CSS for states that need a distinct
// tooltip (e.g., an unbounded existing role).
type hint struct{ ID, Text, AltText string }

type consentProject struct {
	HTMLID, ID, Name, OrgName, Source string
	Allowed, Checked                  bool
}

type consentOrg struct {
	Name     string
	Projects []consentProject
}

type consentTerm struct {
	Days         int
	Label, Until string
	Checked      bool
}

// planExistingRole is an override span for the shared role in the consent plan
// when a (project, audience) already holds a role that outlasts at least one
// selectable key term.
type planExistingRole struct {
	ID    string
	Parts []part
}

// planRow is a line of the plan shown for one audience only (its radio's
// id): the previous key replaced, a project picked by another profile.
type planRow struct {
	For   string
	Parts []part
}

type consentData struct {
	head
	State, Consent string

	ProjectLegend, ChooseProject, NeedAdmin string
	ProjectHint                             hint
	Picked                                  bool
	Orgs                                    []consentOrg
	Projects                                []consentProject
	FieldError, FieldWarning                string

	ForLegend, ForMe, ForMeNote, ForAgent, ForAgentNote, For string
	AgentWarnTitle, AgentWarnText                            string

	TermLegend string
	TermHint   hint
	Terms      []consentTerm

	// PlanAccount, PlanKey and PlanRole are the plan's lines, cut where the
	// account, the project, the role and the day go in.
	PlanAccount               [3]string
	PlanKey                   [2]string
	AccountMe, AccountAgent   string
	PlanAnyProject, RoleName  string
	PlanRole                  [3]string
	PlanRoleUnknown           []part
	PlanRoleFallback          []part
	ShowPlanRole              bool
	PlanRoleHidden            bool
	ShowPlanRoleUnknown       bool
	ShowPlanRoleFallback      bool
	PlanExistingRoles         []planExistingRole
	AccountHint, RoleHint     hint
	Replace, Other            []planRow
	Grant, Cancel, SecretNote string
	SecretHint                hint
}

func (s *session) user() string {
	if s.who.Login == s.who.Sub {
		return ""
	}
	return s.who.Login
}

func consentPage(s *session) page {
	h := newHead(tHeading())
	h.Heading, h.User = tHeading(), s.user()
	d := consentData{head: h, State: s.state, Consent: s.consent,
		ProjectLegend: tProject(), ChooseProject: tChooseProject(), NeedAdmin: tNoRightMark(),
		ProjectHint: hint{ID: "h-project", Text: tNoRightNote()},
		ForLegend:   tForWhom(), ForMe: tForMe(), ForMeNote: tForMeNote(), ForAgent: tForAgent(), ForAgentNote: tForAgentNote(),
		For:            string(ForMe),
		AgentWarnTitle: tAgentWarnTitle(), AgentWarnText: tAgentWarn(),
		TermLegend: tTerm(), TermHint: hint{ID: "h-term", Text: tForeverInConsole()},
		AccountMe: ForMe.account(), AccountAgent: ForAgent.account(),
		PlanAnyProject: tPlanAccountToChoose(), RoleName: tQuoted(auth.LoginRoleDisplayName),
		AccountHint: hint{ID: "h-account", Text: tAccountHint()}, RoleHint: hint{ID: "h-role", Text: tRoleNote()},
		Grant: tGrant(), Cancel: tCancel(), SecretNote: tSecretNote(), SecretHint: hint{ID: "h-secret", Text: tSecretHint()},
	}
	copy(d.PlanAccount[:], cut(tPlanAccount(mark(0), mark(1)), mark(0), mark(1)))
	copy(d.PlanKey[:], cut(tPlanKey(mark(0)), mark(0)))
	copy(d.PlanRole[:], cut(tPlanRole(mark(0), mark(1)), mark(0), mark(1)))
	if s.choice.For == ForAgent {
		d.For = string(ForAgent)
	}
	if s.unchecked != "" {
		d.FieldWarning = tUnchecked()
	}
	var rules strings.Builder
	var hasRules strings.Builder
	pre := s.preselected()
	if pre < 0 && s.choice.Preselect != "" && s.preselectDenied() {
		d.FieldError = projectNoRight(s.choice.PreselectEnv)
	}
	checked, allowed := false, 0
	for _, p := range s.projects {
		if p.Allowed {
			allowed++
		}
	}
	for i, p := range s.projects {
		cp := consentProject{HTMLID: fmt.Sprintf("p%d", i), ID: p.ID, Name: p.Name, OrgName: p.CustomerName, Allowed: p.Allowed}
		if i == 0 || p.Customer != s.projects[i-1].Customer {
			d.Orgs = append(d.Orgs, consentOrg{Name: p.CustomerName})
		}
		switch {
		case i == pre:
			cp.Checked, checked = true, true
			if s.choice.PreselectEnv {
				cp.Source = tEnvProjectPicked()
			}
		case pre < 0 && (s.choice.Project != "" || allowed == 1) && p.Allowed && !checked:
			cp.Checked, checked = true, true
		}
		d.Projects = append(d.Projects, cp)
		o := &d.Orgs[len(d.Orgs)-1]
		o.Projects = append(o.Projects, cp)
		hasRules.WriteString(shown(cp.HTMLID))
	}
	d.Picked = checked
	if line, id := s.otherProfile(pre); line != "" {
		d.Other = []planRow{{For: id, Parts: []part{plain(line)}}}
	}
	// The previous key of each audience's profile, deleted after the new
	// one is kept (step 18): a line only where there is one.
	if s.store != nil {
		for _, a := range []Audience{ForMe, ForAgent} {
			if prev := s.store.Previous(a); prev != nil && prev.AccessKeyID != "" {
				d.Replace = append(d.Replace, planRow{For: "a-" + string(a),
					Parts: fill(tPlanReplace(mark(0)), bold(config.MaskKeyID(prev.KeyID)))})
			}
		}
	}
	if !s.until.IsZero() {
		d.Until = tPageUntil(s.until)
	}
	days := s.choice.Days
	if !containsInt(Terms, days) {
		days = DefaultTerm
	}
	now := s.cfg.Now()
	s.previewNow = now
	for _, n := range Terms {
		d.Terms = append(d.Terms, consentTerm{Days: n, Label: tDays(n),
			Until: day(keyTermUntil(now, n)), Checked: n == days})
		id := fmt.Sprintf("t-%d", n)
		rules.WriteString("#" + id + ":checked ~ .cbody .s-" + id + " { display: inline; }\n" +
			"#" + id + ":checked ~ .cbody .seg label[for=" + id + "] { background: var(--bg2); color: var(--text); }\n" +
			"#" + id + ":focus-visible ~ .cbody .seg label[for=" + id + "] { outline: 2px solid var(--primary); outline-offset: 2px; }\n")
	}
	type previewEntry struct {
		domRef          string
		aud             Audience
		er              existingRole
		matchDays       []int
		overrideDays    []int
		blockedDays     []int
		keysUnknownDays []int
	}
	var confirmedEntries []previewEntry
	var anyUnknown, anyMatchesKey, anyOverride, anyUnbounded bool
	allUnbounded := true
	allUnparseable := true
	for i, p := range s.projects {
		if !p.Allowed {
			continue
		}
		domRef := fmt.Sprintf("p%d", i)
		for _, aud := range []Audience{ForMe, ForAgent} {
			er, ok := p.ExistingRoles[aud]
			if !ok || !er.Checked {
				anyUnknown = true
				allUnbounded = false
				allUnparseable = false
				continue
			}
			if er.Unbounded {
				anyUnbounded = true
			} else {
				allUnbounded = false
			}
			if !er.Unparseable {
				allUnparseable = false
			}
			entry := previewEntry{domRef: domRef, aud: aud, er: er}
			for _, n := range Terms {
				keyUntil := keyTermUntil(now, n)
				switch {
				case er.Unparseable || roleLongerThanKey(er.ExpiresAt, er.Unbounded, keyUntil):
					entry.overrideDays = append(entry.overrideDays, n)
				case er.OtherActiveKeys && !er.ExpiresAt.IsZero():
					entry.blockedDays = append(entry.blockedDays, n)
				case er.AccessKeysUnknown && !er.ExpiresAt.IsZero():
					entry.keysUnknownDays = append(entry.keysUnknownDays, n)
				default:
					entry.matchDays = append(entry.matchDays, n)
				}
			}
			anyMatchesKey = anyMatchesKey || len(entry.matchDays) > 0
			anyOverride = anyOverride || len(entry.overrideDays) > 0 || len(entry.blockedDays) > 0 || len(entry.keysUnknownDays) > 0
			confirmedEntries = append(confirmedEntries, entry)
		}
	}
	if anyUnbounded {
		if allUnbounded && !anyUnknown {
			d.AccountHint = hint{ID: "h-account", Text: tAccountHintUnbounded()}
		} else {
			d.AccountHint = hint{ID: "h-account", Text: tAccountHint(), AltText: tAccountHintUnbounded()}
			for _, e := range confirmedEntries {
				if !e.er.Unbounded {
					continue
				}
				sel := "#a-" + string(e.aud) + ":checked ~ .cbody:has(#" + e.domRef + ":checked)"
				hasRules.WriteString(sel + " .h-account-alt { display: inline; }\n")
				hasRules.WriteString(sel + " .h-account-def { display: none; }\n")
			}
		}
	}

	roleParts := func(er existingRole) []part {
		switch {
		case er.Unbounded:
			return fill(tPlanExistingRole(mark(0), mark(1), true), bold(tQuoted(auth.LoginRoleDisplayName)), bold(tUnbounded()))
		case er.Unparseable:
			return fill(tPlanRoleUnparseable(mark(0)), bold(tQuoted(auth.LoginRoleDisplayName)))
		default:
			return fill(tPlanExistingRole(mark(0), mark(1), false), bold(tQuoted(auth.LoginRoleDisplayName)), bold(day(er.ExpiresAt)))
		}
	}
	termSel := func(aud Audience, days int, domRef string) string {
		return fmt.Sprintf("#a-%s:checked ~ #t-%d:checked ~ .cbody:has(#%s:checked)", aud, days, domRef)
	}

	switch {
	case !anyMatchesKey && !anyOverride:
		// Preview unavailable for all allowed choices (403, timeout, read
		// error, unconfirmed role ID, or beyond the preview cap): render only
		// the honest neutral text.
		d.ShowPlanRoleUnknown = true
		d.PlanRoleUnknown = fill(tPlanRoleUnknown(mark(0)), bold(tQuoted(auth.LoginRoleDisplayName)))
	case !anyUnknown && !anyMatchesKey && allUnparseable && len(confirmedEntries) > 0:
		// Every allowed choice already has an active role with an unparseable
		// expiry that this sign-in will leave unchanged.
		d.ShowPlanRoleUnknown = true
		d.PlanRoleUnknown = fill(tPlanRoleUnparseable(mark(0)), bold(tQuoted(auth.LoginRoleDisplayName)))
	case !anyUnknown && !anyMatchesKey && allUnbounded && len(confirmedEntries) > 0:
		// Every allowed choice already holds an unbounded role: render it
		// directly without relying on :has().
		d.ShowPlanRoleUnknown = true
		d.PlanRoleUnknown = fill(tPlanExistingRole(mark(0), mark(1), true), bold(tQuoted(auth.LoginRoleDisplayName)), bold(tUnbounded()))
	case !anyUnknown && !anyOverride && anyMatchesKey:
		// Every allowed choice follows the selected key term with no overrides
		// or blocked extensions: .role-default works with sibling selectors
		// alone (no :has() needed).
		d.ShowPlanRole = true
	default:
		// Progressive enhancement: without :has(), render a complete, truthful
		// neutral fallback line (.role-unknown when any choice is unchecked,
		// .role-fallback when choices vary by project/audience/term). Under
		// @supports selector(:has(*)), hide the fallback and show the exact
		// per-choice span (.role-default, kept override, or blocked extension).
		hideClass := ".role-fallback"
		if anyUnknown {
			d.ShowPlanRoleUnknown = true
			d.PlanRoleUnknown = fill(tPlanRoleUnknown(mark(0)), bold(tQuoted(auth.LoginRoleDisplayName)))
			hideClass = ".role-unknown"
		} else {
			d.ShowPlanRoleFallback = true
			d.PlanRoleFallback = fill(tPlanRoleFallback(mark(0)), bold(tQuoted(auth.LoginRoleDisplayName)))
		}
		d.ShowPlanRole = anyMatchesKey
		d.PlanRoleHidden = anyMatchesKey
		for _, e := range confirmedEntries {
			if len(e.overrideDays) == 0 && len(e.blockedDays) == 0 && len(e.keysUnknownDays) == 0 {
				sel := "#a-" + string(e.aud) + ":checked ~ .cbody:has(#" + e.domRef + ":checked)"
				hasRules.WriteString(sel + " .role-default { display: inline; }\n")
				hasRules.WriteString(sel + " " + hideClass + " { display: none; }\n")
				continue
			}
			for _, n := range e.matchDays {
				sel := termSel(e.aud, n, e.domRef)
				hasRules.WriteString(sel + " .role-default { display: inline; }\n")
				hasRules.WriteString(sel + " " + hideClass + " { display: none; }\n")
			}
			if len(e.overrideDays) > 0 {
				erID := "er-" + e.domRef + "-" + string(e.aud)
				d.PlanExistingRoles = append(d.PlanExistingRoles, planExistingRole{ID: erID, Parts: roleParts(e.er)})
				for _, n := range e.overrideDays {
					sel := termSel(e.aud, n, e.domRef)
					hasRules.WriteString(sel + " .s-" + erID + " { display: inline; }\n")
					hasRules.WriteString(sel + " " + hideClass + " { display: none; }\n")
				}
			}
			if len(e.blockedDays) > 0 {
				blkID := "blk-" + e.domRef + "-" + string(e.aud)
				d.PlanExistingRoles = append(d.PlanExistingRoles, planExistingRole{
					ID:    blkID,
					Parts: fill(tPlanRoleBlocked(mark(0), mark(1)), bold(tQuoted(auth.LoginRoleDisplayName)), bold(day(e.er.ExpiresAt))),
				})
				for _, n := range e.blockedDays {
					sel := termSel(e.aud, n, e.domRef)
					hasRules.WriteString(sel + " .s-" + blkID + " { display: inline; }\n")
					hasRules.WriteString(sel + " " + hideClass + " { display: none; }\n")
				}
			}
			if len(e.keysUnknownDays) > 0 {
				unkID := "unk-" + e.domRef + "-" + string(e.aud)
				d.PlanExistingRoles = append(d.PlanExistingRoles, planExistingRole{
					ID:    unkID,
					Parts: fill(tPlanRoleKeysUnknown(mark(0), mark(1)), bold(tQuoted(auth.LoginRoleDisplayName)), bold(day(e.er.ExpiresAt))),
				})
				for _, n := range e.keysUnknownDays {
					sel := termSel(e.aud, n, e.domRef)
					hasRules.WriteString(sel + " .s-" + unkID + " { display: inline; }\n")
					hasRules.WriteString(sel + " " + hideClass + " { display: none; }\n")
				}
			}
		}
	}
	if hasRules.Len() > 0 {
		rules.WriteString("@supports selector(:has(*)) {\n")
		rules.WriteString(hasRules.String())
		rules.WriteString("}\n")
	}
	// Ids are evo's own (p0…, t-7…, a-me, er-p0-me, blk-p0-me, unk-p0-me): no text of the cloud in the CSS.
	d.Rules = template.CSS(rules.String())
	return page{"consent", d}
}

// otherProfile is the line of a project picked beforehand by the profile
// of the audience the login started with, and the id of the other
// audience, under which it shows: chosen on the page, that one keeps its
// key in another profile (the rest of finding 90 of 1.8). None when the
// project is CLOUDRU_PROJECT_ID's, for both, or one profile keeps both.
func (s *session) otherProfile(pre int) (line, id string) {
	if pre < 0 || s.choice.PreselectEnv || s.store == nil {
		return "", ""
	}
	from, other := ForMe, ForAgent
	if s.choice.For == ForAgent {
		from, other = ForAgent, ForMe
	}
	if a, b := s.store.Profile(from), s.store.Profile(other); a != b {
		return tPreselectOtherProfile(a, b), "a-" + string(other)
	}
	return "", ""
}

func shown(id string) string {
	return ".cbody:has(#" + id + ":checked) .s-" + id + " { display: inline; }\n"
}

// resultData is a page of the end: done, cancelled, an error, a refusal.
type resultData struct {
	head
	// Kind is ok, no or err; Icon is check, close or alarm.
	Kind, Icon string
	Status     string
	Text, Note string
	Rows       []resultRow
	// Tech is the reason, code and step of an error, as the terminal names
	// them.
	Tech, Footer string
}

// resultRow is a line of the result: Icon is user, key or lock.
type resultRow struct {
	Icon  string
	Parts []part
}

func donePage(r Result) page {
	org := ""
	if r.CustomerName != "" {
		org = " · " + r.CustomerName
	}
	account := fill(tDoneAccount(mark(0), mark(1)+mark(2), r.AccountReused), bold(r.Account), bold(r.ProjectName), plain(org))
	var role []part
	switch {
	case r.RoleUnbounded:
		roleText := tDoneRole(mark(0), tUnbounded())
		if r.RoleKept {
			roleText += tDoneRoleKept(false)
		}
		role = fill(roleText, bold(tQuoted(auth.LoginRoleDisplayName)))
	case r.RoleKept && r.RoleExpiresAt.IsZero():
		roleText := tDoneRole(mark(0), tRoleTermUnknown()) + tDoneRoleKept(false)
		role = fill(roleText, bold(tQuoted(auth.LoginRoleDisplayName)))
	default:
		roleText := tDoneRole(mark(0), tUntil(mark(1)))
		if r.RoleKept {
			roleText += tDoneRoleKept(roleLaterDay(r.RoleExpiresAt, r.KeyExpiresAt))
		}
		role = fill(roleText, bold(tQuoted(auth.LoginRoleDisplayName)), bold(day(roleTerm(r))))
	}
	prev := ""
	if r.RevokedKeyID != "" {
		prev = mark(3)
	}
	key := fill(tDoneKey(mark(0), mark(1), mark(2), prev), bold(config.MaskKeyID(r.KeyID)), bold(tQuoted(r.Profile)),
		bold(day(r.KeyExpiresAt)), bold(config.MaskKeyID(r.RevokedKeyID)))
	return page{"done", resultData{head: newHead(pageTitle(tDone())), Kind: "ok", Icon: "check", Status: tDone(),
		Text:   tDoneText(r.Account == ForAgent.account()),
		Rows:   []resultRow{{"user", account}, {"key", role}, {"lock", key}},
		Footer: tRevokeHow(),
	}}
}

// roleTerm is the role's actual term, the key's when unknown; zero when
// unbounded.
func roleTerm(r Result) time.Time {
	if r.RoleExpiresAt.IsZero() && !r.RoleUnbounded {
		return r.KeyExpiresAt
	}
	return r.RoleExpiresAt
}

func cancelledPage() page {
	return page{"cancelled", resultData{head: newHead(pageTitle(tCancelledTitle())), Kind: "no", Icon: "close",
		Status: tCancelledTitle(), Text: tCancelled()}}
}

func errorPage(err error) page {
	status, note, step := tNotComplete(), "", ""
	var ce *clierrors.CLIError
	if errors.As(err, &ce) {
		step, _ = ce.Details["step"].(string)
		switch step {
		case stepCallback, stepToken, stepIDToken, stepCustomers, stepProjects, stepBulk:
			status, note = tSignInFailed(), tNothingMade()
		case stepChoice, stepEvaluate:
			status, note = tNotGranted(), tNothingMade()
		default:
			if left, ok := ce.Details["left"].([]string); ok {
				note = tNothingLeft()
				if len(left) > 0 {
					kept, _ := ce.Details["kept"].([]string)
					unverified, _ := ce.Details["unverified"].([]string)
					unrestored, _ := ce.Details["unrestored"].([]string)
					cleanup, _ := ce.Details["cleanup"].([]string)
					if len(cleanup) == 0 && len(kept) == 0 && len(unverified) == 0 && len(unrestored) == 0 {
						cleanup = left
					}
					note = rollbackHint(cleanup, unverified, unrestored, kept, "")
				}
			}
		}
	}
	return page{"error", resultData{head: newHead(pageTitle(status)), Kind: "err", Icon: "alarm", Status: status,
		Text: err.Error(), Note: note, Tech: tTech(clierrors.Reason(err), clierrors.ExitCode(err), step), Footer: tRetryFooter()}}
}

// refusedPage is a refusal of the loopback that a person's tab meets: its
// text under the product's name, so that the tab is not a bare address
// (№ 26); title heads it where the refusal has one.
func refusedPage(title, text string) page {
	return page{"refused", resultData{head: newHead(product.PageName), Kind: "no", Icon: "alarm", Status: title, Text: text}}
}

// pageTitle is the tab of a page of the end: its status and the product,
// named as on the consent (№ 183).
func pageTitle(status string) string { return status + " — " + product.PageName }
