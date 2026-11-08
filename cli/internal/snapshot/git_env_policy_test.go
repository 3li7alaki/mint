package snapshot

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestProductionGitCommandsUseGitEnv(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate CLI source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		positions := token.NewFileSet()
		file, err := parser.ParseFile(positions, path, nil, 0)
		if err != nil {
			return err
		}
		execName, snapshotName := "", ""
		for _, imported := range file.Imports {
			pkg, _ := strconv.Unquote(imported.Path.Value)
			name := filepath.Base(pkg)
			if imported.Name != nil {
				name = imported.Name.Name
			}
			switch pkg {
			case "os/exec":
				execName = name
			case "mint/internal/snapshot":
				snapshotName = name
			}
		}
		if execName == "" {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		// statehome is outside this patch's scope and only resolves filesystem
		// locations. These exact rev-parse queries read no objects or ancestry.
		locator := rel == "internal/statehome/statehome.go"
		commands := map[*ast.CallExpr]bool{}
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			if locator && identNamed(call.Fun, "git") {
				args := []string{}
				for _, arg := range call.Args[1:] {
					literal, ok := arg.(*ast.BasicLit)
					if !ok {
						t.Errorf("%s: statehome git query must use fixed path arguments", positions.Position(call.Pos()))
						return true
					}
					value, _ := strconv.Unquote(literal.Value)
					args = append(args, value)
				}
				switch strings.Join(args, " ") {
				case "rev-parse --show-toplevel", "rev-parse --path-format=absolute --git-common-dir", "rev-parse --path-format=absolute --git-dir":
				default:
					t.Errorf("%s: statehome exemption cannot read objects or ancestry", positions.Position(call.Pos()))
				}
			}
			function, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || !identNamed(function.X, execName) {
				return true
			}
			arg := 0
			switch function.Sel.Name {
			case "Command":
			case "CommandContext":
				arg = 1
			default:
				return true
			}
			if len(call.Args) > arg {
				if literal, ok := call.Args[arg].(*ast.BasicLit); ok {
					value, _ := strconv.Unquote(literal.Value)
					if value == "git" {
						commands[call] = locator
					}
				}
			}
			return true
		})
		if locator && len(commands) != 1 {
			t.Errorf("%s: statehome exemption permits only its existing git locator helper", path)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			block, ok := node.(*ast.BlockStmt)
			if !ok {
				return true
			}
			for i, statement := range block.List {
				assignment, ok := statement.(*ast.AssignStmt)
				if !ok || len(assignment.Lhs) != 1 || len(assignment.Rhs) != 1 {
					continue
				}
				call, ok := assignment.Rhs[0].(*ast.CallExpr)
				if _, exists := commands[call]; !ok || !exists {
					continue
				}
				command, ok := assignment.Lhs[0].(*ast.Ident)
				if !ok {
					continue
				}
				for _, next := range block.List[i+1:] {
					set, ok := next.(*ast.AssignStmt)
					if !ok || len(set.Lhs) != 1 || len(set.Rhs) != 1 {
						break
					}
					field, ok := set.Lhs[0].(*ast.SelectorExpr)
					if !ok || !identNamed(field.X, command.Name) {
						break
					}
					if field.Sel.Name == "Env" {
						commands[call] = usesGitEnv(set.Rhs[0], file.Name.Name == "snapshot", snapshotName)
						break
					}
				}
			}
			return true
		})
		for command, safe := range commands {
			if !safe {
				t.Errorf("%s: git command must set Env from snapshot.GitEnv() before use", positions.Position(command.Pos()))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func identNamed(node ast.Expr, name string) bool {
	ident, ok := node.(*ast.Ident)
	return ok && ident.Name == name
}

func usesGitEnv(expr ast.Expr, local bool, snapshotName string) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	if identNamed(call.Fun, "append") && len(call.Args) > 0 {
		return usesGitEnv(call.Args[0], local, snapshotName)
	}
	if len(call.Args) != 0 {
		return false
	}
	if local && identNamed(call.Fun, "GitEnv") {
		return true
	}
	function, ok := call.Fun.(*ast.SelectorExpr)
	return ok && snapshotName != "" && identNamed(function.X, snapshotName) && function.Sel.Name == "GitEnv"
}
