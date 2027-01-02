//go:build integration

package aws

import (
	"context"
	"fmt"
	"testing"
	"time"

	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func oneS(v ddbtypes.AttributeValue) string {
	if s, ok := v.(*ddbtypes.AttributeValueMemberS); ok {
		return s.Value
	}
	return ""
}

func TestDynamoPartiQLSelectPaging(t *testing.T) {
	requireLocalStack(t)
	cfg := newTestConfig(t)
	dc := NewDynamoClient(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	table := createWriteTestTable(t, ctx, dc, cfg)
	t.Cleanup(func() { deleteTable(t, cfg, table) })
	for i := 0; i < 5; i++ {
		if err := dc.PutItem(ctx, table, key("p", fmt.Sprintf("s%d", i))); err != nil {
			t.Fatalf("PutItem: %v", err)
		}
	}

	stmt := fmt.Sprintf(`SELECT * FROM %q WHERE pk = 'p'`, table)
	if !IsReadOnlyPartiQL(stmt) {
		t.Fatalf("statement should count as read-only: %s", stmt)
	}
	seen := map[string]bool{}
	next, pages := "", 0
	for {
		page, err := dc.PartiQLSelect(ctx, stmt, next, 2)
		if err != nil {
			t.Fatalf("PartiQLSelect: %v", err)
		}
		pages++
		for _, it := range page.Items {
			seen[oneS(it["sk"])] = true
		}
		if page.NextToken == "" || pages > 10 {
			break
		}
		next = page.NextToken
	}
	if len(seen) != 5 {
		t.Fatalf("saw %d distinct items over %d pages, want 5: %v", len(seen), pages, seen)
	}
	t.Logf("5 items over %d page(s) with limit 2", pages)
}
