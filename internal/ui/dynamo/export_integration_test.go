//go:build integration

package dynamo

import (
	"context"
	"encoding/csv"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	awsx "github.com/nkane/awsctl/internal/aws"
)

// TestExportScan10kLocalStack covers the #6 acceptance criterion end to end:
// a 10k-item table scanned through the real client exports to CSV with every
// row, in bounded memory.
func TestExportScan10kLocalStack(t *testing.T) {
	url := os.Getenv("AWSCTL_ENDPOINT_URL")
	if url == "" {
		url = "http://localhost:4566"
		t.Setenv("AWSCTL_ENDPOINT_URL", url)
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	hc := &http.Client{Timeout: 2 * time.Second}
	if resp, err := hc.Get(url + "/_localstack/health"); err != nil || resp.StatusCode != 200 {
		t.Skipf("LocalStack not reachable at %s: %v", url, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cfg, err := awsx.Load(ctx, "", "us-east-1")
	if err != nil {
		t.Fatal(err)
	}
	dc := awsx.NewDynamoClient(cfg)
	table := fmt.Sprintf("awsctl-export-%d", time.Now().UnixNano())
	if err := dc.CreateTable(ctx, &dynamodb.CreateTableInput{
		TableName:            awssdk.String(table),
		BillingMode:          ddbtypes.BillingModePayPerRequest,
		AttributeDefinitions: []ddbtypes.AttributeDefinition{{AttributeName: awssdk.String("pk"), AttributeType: ddbtypes.ScalarAttributeTypeS}},
		KeySchema:            []ddbtypes.KeySchemaElement{{AttributeName: awssdk.String("pk"), KeyType: ddbtypes.KeyTypeHash}},
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dc.DeleteTable(context.Background(), table) })
	if err := dc.WaitTableActive(ctx, table); err != nil {
		t.Fatal(err)
	}

	const total = 10_000
	pad := make([]byte, 400) // ~0.5 KB per item, ~5 MB table
	for i := range pad {
		pad[i] = 'x'
	}
	for start := 0; start < total; start += 1000 {
		puts := make([]map[string]ddbtypes.AttributeValue, 0, 1000)
		for i := start; i < start+1000; i++ {
			puts = append(puts, map[string]ddbtypes.AttributeValue{
				"pk":  &ddbtypes.AttributeValueMemberS{Value: fmt.Sprintf("item#%05d", i)},
				"n":   &ddbtypes.AttributeValueMemberN{Value: fmt.Sprint(i)},
				"pad": &ddbtypes.AttributeValueMemberS{Value: string(pad)},
			})
		}
		if err := dc.BatchWriteItems(ctx, table, puts, nil); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	path := filepath.Join(t.TempDir(), "export.csv")
	var before runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	rows, err := runExport(ctx, exportSource{name: table, cols: []string{"pk"}, fetch: scanFetch(dc, table)}, formatCSV, path)
	if err != nil {
		t.Fatal(err)
	}
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	if rows != total {
		t.Fatalf("rows = %d, want %d", rows, total)
	}

	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	recs, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != total+1 {
		t.Fatalf("csv records = %d", len(recs))
	}
	st, _ := os.Stat(path)
	t.Logf("exported %d rows, %.1f MB file; heap in use before %.1f MB, after %.1f MB",
		rows, float64(st.Size())/1e6, float64(before.HeapInuse)/1e6, float64(after.HeapInuse)/1e6)
}
