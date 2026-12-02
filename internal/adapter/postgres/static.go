package postgres

import (
	"slices"
	"strconv"
	"strings"

	pg_query "github.com/pganalyze/pg_query_go/v6"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const unknownNodeType = "Node"

var allowedExplainOptions = map[string]bool{
	"format":  true,
	"verbose": true,
	"costs":   true,
}

var grantExplainOptions = map[string]string{
	"analyze": "explain-analyze",
	"timing":  "explain-analyze",
	"buffers": "explain-analyze",
	"summary": "explain-analyze",
}

func checkStatementShape(t *pgTree, grants []string) ([]string, error) {
	stmts := t.Result.GetStmts()
	if len(stmts) != 1 {
		return nil, &Rejection{Rule: ruleStatementCount, Name: strconv.Itoa(len(stmts))}
	}
	root := stmts[0].GetStmt()
	explain := root.GetExplainStmt()
	var used []string
	switch {
	case root.GetSelectStmt() != nil:
	case explain != nil:
		var err error
		used, err = checkExplain(explain, grants)
		if err != nil {
			return nil, err
		}
	default:
		return nil, &Rejection{Rule: ruleStatement, Name: nodeType(root)}
	}
	if err := eachMessage(root.ProtoReflect(), func(m protoreflect.Message) error {
		return checkNestedShape(m, explain)
	}); err != nil {
		return nil, err
	}
	return used, nil
}

func checkExplain(s *pg_query.ExplainStmt, grants []string) ([]string, error) {
	var used []string
	for _, option := range s.GetOptions() {
		name := option.GetDefElem().GetDefname()
		if allowedExplainOptions[name] {
			continue
		}
		if grants != nil {
			if grant, ok := grantExplainOptions[name]; ok {
				if slices.Contains(grants, grant) {
					if !slices.Contains(used, grant) {
						used = append(used, grant)
					}
					continue
				}
				return nil, &Rejection{Rule: ruleGrantRequired, Name: grant, Option: name}
			}
		}
		return nil, &Rejection{Rule: ruleExplainOption, Name: name}
	}
	if s.GetQuery().GetSelectStmt() == nil {
		return nil, &Rejection{Rule: ruleStatement, Name: nodeType(s.GetQuery())}
	}
	return used, nil
}

func checkNestedShape(m protoreflect.Message, explain *pg_query.ExplainStmt) error {
	switch node := m.Interface().(type) {
	case *pg_query.SelectStmt:
		if node.GetIntoClause() != nil {
			return &Rejection{Node: "SelectStmt", Field: "into_clause"}
		}
		if len(node.GetLockingClause()) > 0 {
			return &Rejection{Node: "SelectStmt", Field: "locking_clause"}
		}
	case *pg_query.ExplainStmt:
		if node != explain {
			return &Rejection{Rule: ruleStatement, Name: "ExplainStmt"}
		}
	default:
		if name := string(m.Descriptor().Name()); strings.HasSuffix(name, "Stmt") {
			return &Rejection{Rule: ruleStatement, Name: name}
		}
	}
	return nil
}

func nodeType(n *pg_query.Node) string {
	m := n.ProtoReflect()
	field := m.WhichOneof(m.Descriptor().Oneofs().ByName("node"))
	if field == nil || field.Message() == nil {
		return unknownNodeType
	}
	return string(field.Message().Name())
}
