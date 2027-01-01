// Command api generates the documentation landing page and static Go reference.
package main

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/doc"
	"go/format"
	"go/parser"
	"go/token"
	"html/template"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type entry struct {
	Name, Code, Doc string
	Aliases         []string
}

type reference struct {
	Path, File, Doc string
	Entries         []entry
}

func main() {
	// Use the same files as the local Go build, including build constraints.
	cmd := exec.Command("go", "list", "-json=Name,ImportPath,Dir,GoFiles", "./...")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		log.Fatal(err)
	}
	t := template.Must(template.ParseGlob("docs/api/*.html"))
	var packages []reference
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var pkg struct {
			Name, ImportPath, Dir string
			GoFiles               []string
		}
		if err := dec.Decode(&pkg); err != nil {
			log.Fatal(err)
		}
		if pkg.Name == "main" || len(pkg.GoFiles) == 0 || strings.Contains(pkg.ImportPath, "/internal/") {
			continue
		}
		fset := token.NewFileSet()
		var files []*ast.File
		for _, name := range pkg.GoFiles {
			f, err := parser.ParseFile(fset, filepath.Join(pkg.Dir, name), nil, parser.ParseComments)
			if err != nil {
				log.Fatal(err)
			}
			files = append(files, f)
		}
		p, err := doc.NewFromFiles(fset, files, pkg.ImportPath)
		if err != nil {
			log.Fatal(err)
		}
		r := reference{Path: p.ImportPath, File: strings.ReplaceAll(p.ImportPath, "/", "-") + ".html", Doc: p.Doc}
		r.collect(fset, p)
		write(t, "package.html", "go/"+r.File, r)
		r.Doc, r.Entries = p.Synopsis(p.Doc), nil
		packages = append(packages, r)
	}
	write(t, "go.html", "go/index.html", packages)
	_, err = os.Stat("build/docs/manual/index.html")
	write(t, "index.html", "index.html", err == nil)
}

// go/doc associates constructors, methods and typed constants with their type.
func (r *reference) collect(fset *token.FileSet, p *doc.Package) {
	add := func(name, text string, decl ast.Decl, aliases ...string) {
		var buf bytes.Buffer
		if err := format.Node(&buf, fset, decl); err != nil {
			log.Fatal(err)
		}
		r.Entries = append(r.Entries, entry{name, buf.String(), text, aliases})
	}
	values := func(list []*doc.Value) {
		for _, v := range list {
			add(v.Names[0], v.Doc, v.Decl, v.Names[1:]...)
		}
	}
	funcs := func(prefix string, list []*doc.Func) {
		for _, f := range list {
			add(prefix+f.Name, f.Doc, f.Decl)
		}
	}
	values(p.Consts)
	values(p.Vars)
	funcs("", p.Funcs)
	for _, typ := range p.Types {
		add(typ.Name, typ.Doc, typ.Decl)
		values(typ.Consts)
		values(typ.Vars)
		funcs("", typ.Funcs)
		funcs(typ.Name+".", typ.Methods)
	}
}

func write(t *template.Template, name, path string, data any) {
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, name, data); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("build/docs", path), buf.Bytes(), 0644); err != nil {
		log.Fatal(err)
	}
}
