package aws

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// DynamoClient wraps the SDK DynamoDB client.
type DynamoClient struct {
	api *dynamodb.Client
}

// NewDynamoClient constructs a DynamoClient.
func NewDynamoClient(cfg *Config) *DynamoClient {
	return &DynamoClient{api: dynamodb.NewFromConfig(cfg.AWS)}
}

// ListTables returns all table names in the configured region.
func (c *DynamoClient) ListTables(ctx context.Context) ([]string, error) {
	out := []string{}
	p := dynamodb.NewListTablesPaginator(c.api, &dynamodb.ListTablesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("dynamodb: list tables: %w", err)
		}
		out = append(out, page.TableNames...)
	}
	return out, nil
}

// DescribeTable returns the full table description.
func (c *DynamoClient) DescribeTable(ctx context.Context, name string) (*ddbtypes.TableDescription, error) {
	resp, err := c.api.DescribeTable(ctx, &dynamodb.DescribeTableInput{TableName: &name})
	if err != nil {
		return nil, fmt.Errorf("dynamodb: describe %q: %w", name, err)
	}
	return resp.Table, nil
}

// ScanInput is a thin shim over the SDK input that the UI can populate
// without importing the SDK package directly.
type ScanInput struct {
	Table             string
	Limit             int32
	FilterExpression  string
	ExpressionValues  map[string]ddbtypes.AttributeValue
	ExclusiveStartKey map[string]ddbtypes.AttributeValue
}

// ScanResult holds one page of scan results.
type ScanResult struct {
	Items            []map[string]ddbtypes.AttributeValue
	LastEvaluatedKey map[string]ddbtypes.AttributeValue
	ScannedCount     int32
}

// Scan runs a single page Scan; caller continues paging by passing
// LastEvaluatedKey back as ExclusiveStartKey.
func (c *DynamoClient) Scan(ctx context.Context, in ScanInput) (*ScanResult, error) {
	req := &dynamodb.ScanInput{TableName: &in.Table}
	if in.Limit > 0 {
		req.Limit = &in.Limit
	}
	if in.FilterExpression != "" {
		req.FilterExpression = &in.FilterExpression
	}
	if len(in.ExpressionValues) > 0 {
		req.ExpressionAttributeValues = in.ExpressionValues
	}
	if len(in.ExclusiveStartKey) > 0 {
		req.ExclusiveStartKey = in.ExclusiveStartKey
	}
	resp, err := c.api.Scan(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("dynamodb: scan %q: %w", in.Table, err)
	}
	return &ScanResult{
		Items:            resp.Items,
		LastEvaluatedKey: resp.LastEvaluatedKey,
		ScannedCount:     resp.ScannedCount,
	}, nil
}

// QueryInput drives a single-page Query.
type QueryInput struct {
	Table                  string
	IndexName              string
	KeyConditionExpression string
	FilterExpression       string
	ExpressionValues       map[string]ddbtypes.AttributeValue
	Limit                  int32
	ExclusiveStartKey      map[string]ddbtypes.AttributeValue
}

// QueryResult is the per-page query output.
type QueryResult struct {
	Items            []map[string]ddbtypes.AttributeValue
	LastEvaluatedKey map[string]ddbtypes.AttributeValue
}

// Query executes a single-page DynamoDB Query.
func (c *DynamoClient) Query(ctx context.Context, in QueryInput) (*QueryResult, error) {
	return c.QueryWithNames(ctx, in, nil)
}

// QueryWithNames executes a single-page Query with optional
// ExpressionAttributeNames placeholders (e.g. "#pk" -> "userId").
func (c *DynamoClient) QueryWithNames(ctx context.Context, in QueryInput, names map[string]string) (*QueryResult, error) {
	req := &dynamodb.QueryInput{
		TableName:                 &in.Table,
		KeyConditionExpression:    &in.KeyConditionExpression,
		ExpressionAttributeValues: in.ExpressionValues,
	}
	if len(names) > 0 {
		req.ExpressionAttributeNames = names
	}
	if in.IndexName != "" {
		req.IndexName = &in.IndexName
	}
	if in.FilterExpression != "" {
		req.FilterExpression = &in.FilterExpression
	}
	if in.Limit > 0 {
		req.Limit = &in.Limit
	}
	if len(in.ExclusiveStartKey) > 0 {
		req.ExclusiveStartKey = in.ExclusiveStartKey
	}
	resp, err := c.api.Query(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("dynamodb: query %q: %w", in.Table, err)
	}
	return &QueryResult{Items: resp.Items, LastEvaluatedKey: resp.LastEvaluatedKey}, nil
}

// PartiQL executes a single ExecuteStatement call. UI handles paging by
// passing NextToken back through subsequent calls if needed (omitted here
// for v1 simplicity).
func (c *DynamoClient) PartiQL(ctx context.Context, statement string) ([]map[string]ddbtypes.AttributeValue, error) {
	resp, err := c.api.ExecuteStatement(ctx, &dynamodb.ExecuteStatementInput{Statement: &statement})
	if err != nil {
		return nil, fmt.Errorf("dynamodb: partiql: %w", err)
	}
	return resp.Items, nil
}

// PartiQLPage is one page of ExecuteStatement results.
type PartiQLPage struct {
	Items     []map[string]ddbtypes.AttributeValue
	NextToken string
}

// PartiQLSelect runs one page of a PartiQL statement. Pass the previous
// page's NextToken to continue; limit <= 0 leaves paging to the service. The
// caller is responsible for only sending read statements (see
// IsReadOnlyPartiQL).
func (c *DynamoClient) PartiQLSelect(ctx context.Context, statement, nextToken string, limit int32) (*PartiQLPage, error) {
	in := &dynamodb.ExecuteStatementInput{Statement: &statement}
	if nextToken != "" {
		in.NextToken = &nextToken
	}
	if limit > 0 {
		in.Limit = &limit
	}
	resp, err := c.api.ExecuteStatement(ctx, in)
	if err != nil {
		return nil, fmt.Errorf("dynamodb: partiql: %w", err)
	}
	page := &PartiQLPage{Items: resp.Items}
	if resp.NextToken != nil {
		page.NextToken = *resp.NextToken
	}
	return page, nil
}

// IsReadOnlyPartiQL reports whether statement is a single SELECT. Leading
// whitespace, "--" line comments and "/* */" block comments are skipped, and
// a trailing semicolon is allowed; anything after it is rejected so a SELECT
// can't smuggle a second statement.
func IsReadOnlyPartiQL(statement string) bool {
	s := statement
	for {
		s = strings.TrimLeft(s, " \t\r\n")
		switch {
		case strings.HasPrefix(s, "--"):
			if i := strings.IndexByte(s, '\n'); i >= 0 {
				s = s[i+1:]
			} else {
				s = ""
			}
			continue
		case strings.HasPrefix(s, "/*"):
			i := strings.Index(s, "*/")
			if i < 0 {
				return false
			}
			s = s[i+2:]
			continue
		}
		break
	}
	if len(s) < 6 || !strings.EqualFold(s[:6], "select") {
		return false
	}
	if len(s) > 6 && !isSpaceOrPunct(s[6]) {
		return false // e.g. "selectx"
	}
	// Walk the rest outside string literals ('...') and quoted identifiers
	// ("..."): no second statement after ';', and no write keyword as a bare
	// word (a newline-separated "SELECT ...\nDELETE ..." must not slip by).
	var word strings.Builder
	flush := func() bool {
		w := strings.ToLower(word.String())
		word.Reset()
		return !partiqlWriteWords[w]
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\'' || c == '"':
			if !flush() {
				return false
			}
			j := i + 1
			for ; j < len(s); j++ {
				if s[j] == c {
					if j+1 < len(s) && s[j+1] == c { // doubled quote = escape
						j++
						continue
					}
					break
				}
			}
			if j >= len(s) {
				return false // unterminated literal
			}
			i = j
		case c == ';':
			if !flush() || strings.TrimSpace(s[i+1:]) != "" {
				return false
			}
			return true
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9':
			word.WriteByte(c)
		default:
			if !flush() {
				return false
			}
		}
	}
	return flush()
}

// partiqlWriteWords are statement keywords that mutate data; none may appear
// unquoted in a read-only statement.
var partiqlWriteWords = map[string]bool{
	"insert": true, "update": true, "delete": true, "upsert": true,
	"replace": true, "remove": true, "exists": true,
}

func isSpaceOrPunct(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '*' || b == '"'
}

// PutItem is exposed only for tests/seeding; the UI never calls it in v1
// (read-only). v2 will gate any mutating wrappers behind --unsafe.
func (c *DynamoClient) PutItem(ctx context.Context, table string, item map[string]ddbtypes.AttributeValue) error {
	_, err := c.api.PutItem(ctx, &dynamodb.PutItemInput{TableName: &table, Item: item})
	if err != nil {
		return fmt.Errorf("dynamodb: put item %q: %w", table, err)
	}
	return nil
}

// DeleteItem removes a single item by its primary key. A delete of a
// non-existent key is a no-op (DynamoDB returns success).
func (c *DynamoClient) DeleteItem(ctx context.Context, table string, key map[string]ddbtypes.AttributeValue) error {
	_, err := c.api.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: &table, Key: key})
	if err != nil {
		return fmt.Errorf("dynamodb: delete item %q: %w", table, err)
	}
	return nil
}

// BatchWriteItems applies puts and deletes to one table using BatchWriteItem.
// Requests are chunked to the 25-item service limit and UnprocessedItems are
// retried a bounded number of times. An empty puts+deletes is a no-op.
func (c *DynamoClient) BatchWriteItems(ctx context.Context, table string, puts []map[string]ddbtypes.AttributeValue, deletes []map[string]ddbtypes.AttributeValue) error {
	reqs := make([]ddbtypes.WriteRequest, 0, len(puts)+len(deletes))
	for _, it := range puts {
		reqs = append(reqs, ddbtypes.WriteRequest{PutRequest: &ddbtypes.PutRequest{Item: it}})
	}
	for _, k := range deletes {
		reqs = append(reqs, ddbtypes.WriteRequest{DeleteRequest: &ddbtypes.DeleteRequest{Key: k}})
	}
	const maxBatch = 25
	for i := 0; i < len(reqs); i += maxBatch {
		end := i + maxBatch
		if end > len(reqs) {
			end = len(reqs)
		}
		batch := map[string][]ddbtypes.WriteRequest{table: reqs[i:end]}
		for attempt := 0; ; attempt++ {
			out, err := c.api.BatchWriteItem(ctx, &dynamodb.BatchWriteItemInput{RequestItems: batch})
			if err != nil {
				return fmt.Errorf("dynamodb: batch write %q: %w", table, err)
			}
			if len(out.UnprocessedItems[table]) == 0 {
				break
			}
			if attempt >= 8 {
				return fmt.Errorf("dynamodb: batch write %q: %d unprocessed items after retries", table, len(out.UnprocessedItems[table]))
			}
			batch = out.UnprocessedItems
		}
	}
	return nil
}

// DeleteTable issues a DeleteTable request. It returns once the request is
// accepted; the table transitions through DELETING asynchronously.
func (c *DynamoClient) DeleteTable(ctx context.Context, name string) error {
	_, err := c.api.DeleteTable(ctx, &dynamodb.DeleteTableInput{TableName: &name})
	if err != nil {
		return fmt.Errorf("dynamodb: delete table %q: %w", name, err)
	}
	return nil
}

// GetItem fetches a single item by primary key. Returns nil item if not found.
func (c *DynamoClient) GetItem(ctx context.Context, table string, key map[string]ddbtypes.AttributeValue) (map[string]ddbtypes.AttributeValue, error) {
	resp, err := c.api.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      &table,
		Key:            key,
		ConsistentRead: nil,
	})
	if err != nil {
		return nil, fmt.Errorf("dynamodb: get item %q: %w", table, err)
	}
	return resp.Item, nil
}

// CreateTable is exposed only for tests/seeding (see PutItem note).
func (c *DynamoClient) CreateTable(ctx context.Context, in *dynamodb.CreateTableInput) error {
	_, err := c.api.CreateTable(ctx, in)
	if err != nil {
		return fmt.Errorf("dynamodb: create table: %w", err)
	}
	return nil
}

// WaitTableActive blocks until the named table reaches ACTIVE status or ctx
// is cancelled.
func (c *DynamoClient) WaitTableActive(ctx context.Context, name string) error {
	w := dynamodb.NewTableExistsWaiter(c.api)
	return w.Wait(ctx, &dynamodb.DescribeTableInput{TableName: &name}, 60_000_000_000) // 60s
}
