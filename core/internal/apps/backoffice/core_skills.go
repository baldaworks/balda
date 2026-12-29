package backoffice

import (
	"context"
	"slices"
	"strings"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/internal/projection"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/skillcmd"
)

type skillPrincipalKey struct{}

func (a *coreApplication) skillActor(ctx context.Context) (skillcmd.Authority, error) {
	p, ok := ctx.Value(skillPrincipalKey{}).(security.Principal)
	if !ok {
		return skillcmd.Authority{}, security.ErrForbidden
	}
	if a.skills == nil {
		return skillcmd.Authority{}, skillcmd.ErrUnavailable
	}
	return skillAuthority(p), nil
}

func (a *coreApplication) skillInventory(ctx context.Context) (*projection.SkillsView, error) {
	authority, err := a.skillActor(ctx)
	if err != nil {
		return nil, err
	}
	inventory, err := a.skills.Inventory(ctx, authority)
	if err != nil {
		return nil, err
	}
	return projection.ProjectSkills(inventory), nil
}

func coreSkillMetadata(view *projection.SkillsView) coreapi.SkillMetadata {
	return coreapi.SkillMetadata{ExpectedState: view.ExpectedState, Pending: view.Pending, Diagnostics: append([]string{}, view.Diagnostics...)}
}

func coreSkillRow(row projection.SkillRow) coreapi.SkillRow {
	projected := coreapi.SkillRow{
		Name: row.Name, QualifiedID: row.ID.String(), Description: row.Description, Ownership: string(row.Ownership), SourceLabel: row.SourceLabel,
		Revision: string(row.Revision), CurrentRevision: string(row.CurrentRevision), Enabled: row.Enabled, Pending: row.Pending,
		DetailPath: row.DetailPath, PluginPath: row.PluginPath,
	}
	if row.Ownership == skillcmd.OwnershipManaged {
		projected.ManagedID = row.ID.Source.Name
	}
	return projected
}

func (a *coreApplication) ListSkills(ctx context.Context, params coreapi.ListSkillsParams) (coreapi.ListSkillsRes, error) {
	view, err := a.skillInventory(ctx)
	if err != nil {
		return nil, err
	}
	search := strings.ToLower(strings.TrimSpace(params.Q.Or("")))
	ownership := params.Ownership.Or(coreapi.ListSkillsOwnershipAll)
	rows := make([]coreapi.SkillRow, 0, len(view.Rows))
	for _, row := range view.Rows {
		if (ownership == coreapi.ListSkillsOwnershipAll || string(ownership) == string(row.Ownership)) &&
			strings.Contains(strings.ToLower(row.Name+" "+row.Description+" "+row.SourceLabel), search) {
			rows = append(rows, coreSkillRow(row))
		}
	}
	slices.SortFunc(rows, func(first, second coreapi.SkillRow) int {
		if cmp := strings.Compare(first.Name, second.Name); cmp != 0 {
			return cmp
		}
		return strings.Compare(first.DetailPath, second.DetailPath)
	})
	if params.Sort.Or(coreapi.ListSkillsSortAsc) == coreapi.ListSkillsSortDesc {
		slices.Reverse(rows)
	}
	page, size := params.Page.Or(1), params.PerPage.Or(10)
	total := len(rows)
	start := total
	if page-1 <= total/size {
		start = (page - 1) * size
	}
	return &coreapi.SkillPage{Items: rows[start : start+min(size, total-start)], Total: total, Metadata: coreSkillMetadata(view)}, nil
}

func (a *coreApplication) GetManagedSkill(ctx context.Context, params coreapi.GetManagedSkillParams) (coreapi.GetManagedSkillRes, error) {
	view, err := a.skillInventory(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range view.Rows {
		if row.Ownership == skillcmd.OwnershipManaged && row.ID.Source.Name == params.ID {
			return &coreapi.SkillDetail{Row: coreSkillRow(row), Metadata: coreSkillMetadata(view)}, nil
		}
	}
	return nil, skillcmd.ErrNotFound
}

func (a *coreApplication) GetSkillContribution(ctx context.Context, params coreapi.GetSkillContributionParams) (coreapi.GetSkillContributionRes, error) {
	view, err := a.skillInventory(ctx)
	if err != nil {
		return nil, err
	}
	id, err := projection.SkillContributionToken(params.ID)
	if err != nil {
		return nil, err
	}
	for _, row := range view.Rows {
		if row.Ownership != skillcmd.OwnershipManaged && row.ID == id {
			return &coreapi.SkillDetail{Row: coreSkillRow(row), Metadata: coreSkillMetadata(view)}, nil
		}
	}
	return nil, skillcmd.ErrNotFound
}

func coreSkillMutation(id, expected string, actor skillcmd.Authority) skillcmd.Mutation {
	return skillcmd.Mutation{ID: runtimecatalogcmd.SourceID{Kind: runtimecatalogcmd.SourceKindUserSkill, Name: id},
		ExpectedState: strings.TrimSpace(expected), Authority: actor}
}

func (a *coreApplication) ReviewSkill(ctx context.Context, req *coreapi.SkillReviewRequest) (coreapi.ReviewSkillRes, error) {
	actor, err := a.skillActor(ctx)
	if err != nil {
		return nil, err
	}
	var candidate skillcmd.Candidate
	if id, ok := req.ManagedID.Get(); ok {
		if id == "" || req.Source.IsSet() || req.Ref.IsSet() || req.Path.IsSet() {
			return nil, skillcmd.ErrInvalid
		}
		candidate, err = a.skills.ReviewUpdate(ctx, coreSkillMutation(id, req.ExpectedState, actor))
	} else {
		candidate, err = a.skills.ReviewInstall(ctx, SkillsInstall{Source: req.Source.Or(""), Ref: req.Ref.Or(""),
			Path: req.Path.Or(""), ExpectedState: req.ExpectedState, Authority: actor})
	}
	if err != nil {
		return nil, err
	}
	return &coreapi.SkillCandidate{Handle: candidate.Handle, Entry: coreSkillRow(projection.ProjectSkillRow(candidate.Entry)),
		SkillPath: candidate.SkillPath, ResolvedCommit: candidate.ResolvedCommit, ExpiresAt: candidate.ExpiresAt}, nil
}

func coreSkillOutcome(outcome skillcmd.Outcome, err error) (*coreapi.SkillOutcome, error) {
	if err != nil && (!outcome.Accepted || !outcome.Pending) {
		return nil, err
	}
	path := string(projection.LocationSkills)
	if outcome.Entry != nil {
		path = projection.SkillDetailPath(*outcome.Entry)
	}
	return &coreapi.SkillOutcome{Path: path, Pending: outcome.Pending}, nil
}

func (a *coreApplication) AcceptSkill(ctx context.Context, req *coreapi.SkillAcceptRequest) (coreapi.AcceptSkillRes, error) {
	actor, err := a.skillActor(ctx)
	if err != nil {
		return nil, err
	}
	return coreSkillOutcome(a.skills.Accept(ctx, req.Handle, actor))
}

func (a *coreApplication) ChangeSkill(ctx context.Context, req *coreapi.SkillChangeRequest, params coreapi.ChangeSkillParams) (coreapi.ChangeSkillRes, error) {
	actor, err := a.skillActor(ctx)
	if err != nil {
		return nil, err
	}
	op := skillcmd.Operation(req.Operation)
	if (op == skillcmd.OperationDisable || op == skillcmd.OperationRemove) && !req.Confirm {
		return nil, skillcmd.ErrInvalid
	}
	return coreSkillOutcome(a.skills.Change(ctx, op, coreSkillMutation(params.ID, req.ExpectedState, actor)))
}

func (a *coreApplication) RefreshSkills(ctx context.Context, req *coreapi.SkillExpectedState) (coreapi.RefreshSkillsRes, error) {
	actor, err := a.skillActor(ctx)
	if err != nil {
		return nil, err
	}
	return coreSkillOutcome(a.skills.Refresh(ctx, skillcmd.Mutation{ExpectedState: req.ExpectedState, Authority: actor}))
}

func (a *coreApplication) RetrySkillPublication(ctx context.Context) (coreapi.RetrySkillPublicationRes, error) {
	actor, err := a.skillActor(ctx)
	if err != nil {
		return nil, err
	}
	return coreSkillOutcome(a.skills.RetryPublication(ctx, actor))
}
