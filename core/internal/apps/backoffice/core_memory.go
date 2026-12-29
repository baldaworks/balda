package backoffice

import (
	"context"
	"slices"
	"strconv"

	coreapi "github.com/baldaworks/balda/api/core/gen"
	"github.com/baldaworks/balda/core/internal/apps/backoffice/security"
	"github.com/baldaworks/balda/core/internal/apps/balda/memorycmd"
)

type memoryPrincipalKey struct{}

const maxFactBytes = 1 << 20

func (a *coreApplication) memoryActor(ctx context.Context) (memorycmd.Authority, error) {
	p, ok := ctx.Value(memoryPrincipalKey{}).(security.Principal)
	if !ok {
		return memorycmd.Authority{}, security.ErrForbidden
	}
	if a.factMemory == nil {
		return memorycmd.Authority{}, memorycmd.ErrUnavailable
	}
	return factMemoryAuthority(p), nil
}

func coreMemoryFact(fact memorycmd.Fact) coreapi.MemoryFact {
	return coreapi.MemoryFact{ID: strconv.FormatInt(fact.ID, 10), Fact: fact.Fact, CreatedAt: fact.CreatedAt}
}

func (a *coreApplication) ListMemoryFacts(ctx context.Context, params coreapi.ListMemoryFactsParams) (coreapi.ListMemoryFactsRes, error) {
	actor, err := a.memoryActor(ctx)
	if err != nil {
		return nil, err
	}
	inv, err := a.factMemory.Inventory(ctx, params.Q.Or(""), actor)
	if err != nil {
		return nil, err
	}
	if params.Sort.Or(coreapi.ListMemoryFactsSortAsc) == coreapi.ListMemoryFactsSortDesc {
		slices.Reverse(inv.Facts)
	}
	page, size := params.Page.Or(1), params.PerPage.Or(10)
	total := len(inv.Facts)
	start := total
	if page-1 <= total/size {
		start = (page - 1) * size
	}
	items := make([]coreapi.MemoryFact, 0, min(size, total-start))
	for _, fact := range inv.Facts[start : start+min(size, total-start)] {
		items = append(items, coreMemoryFact(fact))
	}
	return &coreapi.MemoryFactPage{Items: items, Total: total, TotalFacts: inv.TotalFacts, Enabled: inv.Enabled, UpdatedAt: inv.UpdatedAt}, nil
}

func (a *coreApplication) GetMemoryFact(ctx context.Context, params coreapi.GetMemoryFactParams) (coreapi.GetMemoryFactRes, error) {
	actor, err := a.memoryActor(ctx)
	if err != nil {
		return nil, err
	}
	id, err := factMemoryID(params.ID)
	if err != nil {
		return nil, err
	}
	editor, err := a.factMemory.Get(ctx, id, actor)
	if err != nil {
		return nil, err
	}
	return &coreapi.MemoryFactEditor{Row: coreMemoryFact(editor.Fact), ExpectedVersion: strconv.FormatInt(editor.ExpectedVersion, 10)}, nil
}

func (a *coreApplication) CreateMemoryFact(ctx context.Context, req *coreapi.MemoryFactCreate) (coreapi.CreateMemoryFactRes, error) {
	actor, err := a.memoryActor(ctx)
	if err != nil {
		return nil, err
	}
	if len(req.Fact) > maxFactBytes {
		return nil, memorycmd.ErrInvalid
	}
	fact, err := a.factMemory.Create(ctx, memorycmd.Create{Fact: req.Fact, Authority: actor})
	if err != nil {
		return nil, err
	}
	result := coreMemoryFact(fact)
	return &result, nil
}

func (a *coreApplication) EditMemoryFact(ctx context.Context, req *coreapi.MemoryFactEdit, params coreapi.EditMemoryFactParams) (coreapi.EditMemoryFactRes, error) {
	actor, err := a.memoryActor(ctx)
	if err != nil {
		return nil, err
	}
	id, err := factMemoryID(params.ID)
	version, versionErr := factMemoryID(req.ExpectedVersion)
	if err != nil || versionErr != nil || len(req.Fact) > maxFactBytes {
		return nil, memorycmd.ErrInvalid
	}
	fact, err := a.factMemory.Edit(ctx, memorycmd.Edit{ID: id, Fact: req.Fact, ExpectedVersion: version, Authority: actor})
	if err != nil {
		return nil, err
	}
	result := coreMemoryFact(fact)
	return &result, nil
}

func (a *coreApplication) DeleteMemoryFact(ctx context.Context, req *coreapi.MemoryFactDelete, params coreapi.DeleteMemoryFactParams) (coreapi.DeleteMemoryFactRes, error) {
	actor, err := a.memoryActor(ctx)
	if err != nil {
		return nil, err
	}
	id, err := factMemoryID(params.ID)
	version, versionErr := factMemoryID(req.ExpectedVersion)
	if err != nil || versionErr != nil || !req.Confirm {
		return nil, memorycmd.ErrInvalid
	}
	if err := a.factMemory.Delete(ctx, memorycmd.Delete{ID: id, ExpectedVersion: version, Authority: actor}); err != nil {
		return nil, err
	}
	return &coreapi.DeleteMemoryFactNoContent{}, nil
}
