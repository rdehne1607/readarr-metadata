package internal

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Khan/genqlient/graphql"
	"github.com/blampe/rreading-glasses/hardcover"
)

// Reuse the pinned generated fragments and decoders so lookup and import agree.
func searchFragment(op, name string) string {
	start := strings.Index(op, "fragment "+name+" on ")
	if start < 0 {
		panic("missing Hardcover fragment " + name)
	}
	return op[start:]
}

var worksQuery = `query LookupWorks($ids: [Int!]!) {
 books(where:{id:{_in:$ids}}){ canonical_id ...DefaultEditions }
}
` + searchFragment(hardcover.GetWork_Operation, "DefaultEditions")

var editionsQuery = `query LookupEditions($ids: [Int!]!) {
 editions(where:{id:{_in:$ids}}){ ...EditionInfo book { ...WorkInfo } }
}
` + searchFragment(hardcover.GetEdition_Operation, "EditionInfo")

func (g *HCGetter) lookupIDs(ctx context.Context, op, query string, ids []int64, result any) error {
	req := &graphql.Request{OpName: op, Query: query, Variables: map[string]any{"ids": ids}}
	return g.gql.MakeRequest(ctx, req, &graphql.Response{Data: result})
}

// A page of up to 15 matches costs two list fields instead of two per hit.
// Cache complete edition records for the subsequent Bookshelf /book/bulk call.
// Leave the full work and author caches to their ordinary import workflows.
func (g *HCGetter) searchPage(ctx context.Context, ids []int64) ([]SearchResource, error) {
	pending := ids
	works := map[int64]hardcover.WorkInfo{}
	for len(pending) > 0 {
		var result struct {
			Books []hardcover.WorkInfo `json:"books"`
		}
		if err := g.lookupIDs(ctx, "LookupWorks", worksQuery, pending, &result); err != nil {
			return nil, fmt.Errorf("lookup works: %w", err)
		}
		for _, w := range result.Books {
			works[w.Id] = w
		}
		pending = nil
		for _, w := range result.Books {
			if w.Canonical_id != 0 {
				if _, ok := works[w.Canonical_id]; !ok {
					pending = append(pending, w.Canonical_id)
				}
			}
		}
		if len(works) > 120 {
			return nil, fmt.Errorf("unexpected Hardcover canonical chain")
		}
	}
	var selected []int64
	seen := map[int64]bool{}
	for _, id := range ids {
		w := works[id]
		for n := 0; w.Canonical_id != 0 && n < len(works); n++ {
			w = works[w.Canonical_id]
		}
		if w.Id == 0 || w.Canonical_id != 0 {
			continue
		}
		edition := bestHardcoverEdition(w.DefaultEditions, 0)
		if edition != 0 && !seen[edition] {
			seen[edition] = true
			selected = append(selected, edition)
		}
	}
	if len(selected) == 0 {
		return []SearchResource{}, nil
	}
	var result struct {
		Editions []hardcover.GetEditionEditions_by_pkEditions `json:"editions"`
	}
	if err := g.lookupIDs(ctx, "LookupEditions", editionsQuery, selected, &result); err != nil {
		return nil, fmt.Errorf("lookup editions: %w", err)
	}
	byID := map[int64]SearchResource{}
	for _, e := range result.Editions {
		w, err := mapHardcoverToWorkResource(ctx, e.EditionInfo, e.Book.WorkInfo)
		if err != nil || len(w.Authors) == 0 {
			continue
		}
		payload, err := json.Marshal(w)
		if err != nil {
			return nil, err
		}
		if _, ttl, ok := g.cache.GetWithTTL(ctx, BookKey(e.Id)); !ok || ttl <= 0 {
			g.cache.Set(ctx, BookKey(e.Id), payload, fuzz(_editionTTL, 2.0))
		}
		byID[e.Id] = SearchResource{BookID: e.Id, WorkID: w.ForeignID, Author: SearchResourceAuthor{ID: w.Authors[0].ForeignID}}
	}
	rows := []SearchResource{}
	for _, id := range selected {
		if hit, ok := byID[id]; ok {
			rows = append(rows, hit)
		}
	}
	return rows, nil
}
