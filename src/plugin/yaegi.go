package plugin

import (
	"AgentSmith-HUB/logger"
	"context"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"

	"github.com/traefik/yaegi/v2/stdtypes"
	"github.com/traefik/yaegi/v2/vm"
)

const pluginPath = "AgentSmith-HUB/userplugin"

var redisTypes = sync.OnceValues(func() (*types.Package, error) {
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "redis.go", redisDecls, 0)
	if err != nil {
		return nil, err
	}
	return (&types.Config{}).Check(pluginRedisImportPath, fs, []*ast.File{f}, nil)
})

type pluginImporter struct{ *stdtypes.Universe }

func (i pluginImporter) Import(path string) (*types.Package, error) {
	if path == pluginRedisImportPath {
		return redisTypes()
	}
	return i.Universe.Import(path)
}

// vm.Load runs package initializers. For read-only Verify/Inspect, type-check
// against the same embedded standard library without loading executable code.
func checkPlugin(fs *token.FileSet, file *ast.File, eval *ast.FuncDecl, info *pluginSourceInfo) error {
	std, err := stdtypes.Load()
	if err != nil {
		return err
	}
	var first error
	cfg := types.Config{Importer: pluginImporter{std}, GoVersion: std.GoVersion, Error: func(e error) {
		// Match vm.Options.IgnoreSoftErrors for older Yaegi plugins.
		if te, ok := e.(types.Error); ok && te.Soft && (strings.Contains(te.Msg, "not used") || strings.Contains(te.Msg, "no new variables on left side of :=")) {
			return
		}
		if first == nil {
			first = e
		}
	}}
	pkg, err := cfg.Check(pluginPath, fs, []*ast.File{file}, nil)
	if first != nil {
		return first
	}
	if pkg == nil {
		return err
	}
	sig := pkg.Scope().Lookup("Eval").Type().(*types.Signature)
	if sig.TypeParams().Len() > 0 {
		return fmt.Errorf("Eval cannot have type parameters")
	}
	results := sig.Results()
	n := results.Len()
	if (n != 2 && n != 3) || !types.Identical(results.At(n-2).Type(), types.Typ[types.Bool]) ||
		!types.AssignableTo(results.At(n-1).Type(), types.Universe.Lookup("error").Type()) {
		return fmt.Errorf("%s: Eval must return (bool, error) or (value, bool, error)", fs.Position(eval.Pos()))
	}
	info.ReturnType = "bool"
	if n == 3 {
		info.ReturnType = "interface{}"
	}
	params := sig.Params()
	for i := range params.Len() {
		t := params.At(i).Type()
		if sig.Variadic() && i == params.Len()-1 {
			t = t.(*types.Slice).Elem()
		}
		info.argTypes = append(info.argTypes, hostArgType(t))
	}
	if sig.Variadic() {
		// Avoid shadowing existing names, including file-local import aliases.
		info.entry = "HubVariadicEval"
		for pkg.Scope().Lookup(info.entry) != nil || pkg.Scope().Child(0).Lookup(info.entry) != nil {
			info.entry += "_"
		}
		// Plugin.Call only accepts fixed arity. Append an adapter to the same
		// file so user types and import aliases keep their original bindings.
		var params, args []string
		for i, param := range info.Parameters {
			name := fmt.Sprintf("a%d", i)
			typ := param.Type
			arg := name
			if i == len(info.Parameters)-1 {
				typ = "[]" + strings.TrimPrefix(typ, "...")
				arg += "..."
			}
			params = append(params, name+" "+typ)
			args = append(args, arg)
		}
		var ret []string
		for _, expr := range flattenFieldTypes(eval.Type.Results) {
			ret = append(ret, formatASTType(fs, expr))
		}
		info.wrapper = fmt.Sprintf("\nfunc %s(%s) (%s) {return Eval(%s)}\n", info.entry, strings.Join(params, ","), strings.Join(ret, ","), strings.Join(args, ","))
	}
	return nil
}

func (p *Plugin) yaegiLoad() (err error) {
	defer p.recoverLoadPanic(&err)
	info, err := inspectPluginCode(string(p.Payload))
	if err != nil {
		return err
	}
	// v2 reads Go modules. Keep source out of the project directory and
	// remove it as soon as the VM has built its in-memory program.
	dir, err := os.MkdirTemp("", "hub-plugin-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	write := func(path, source string) error {
		name := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return err
		}
		return os.WriteFile(name, []byte(source), 0600)
	}
	if err = write("go.mod", "module AgentSmith-HUB\n\ngo 1.27\n"); err != nil {
		return err
	}
	if err = write("userplugin/plugin.go", string(p.Payload)+info.wrapper); err != nil {
		return err
	}
	// The restricted VM has its own flag.CommandLine. Copy only config_root
	// into it. config.go sorts before plugin.go so package variables as well
	// as init and Eval can use flag.Lookup without accessing the host FlagSet.
	if info.usesFlag {
		if root := flag.Lookup("config_root"); root != nil && root.Value.String() != "" {
			src := fmt.Sprintf("package plugin\nimport \"flag\"\nvar _ = flag.String(\"config_root\", %q, \"\")\n", root.Value.String())
			if err = write("userplugin/config.go", src); err != nil {
				return err
			}
		}
	}
	name := p.Name
	opts := vm.Options{
		Dir: dir, Root: dir, IgnoreSoftErrors: true, Cancel: true,
		GoPanic: func(v any) { logger.PluginError("plugin background panic", "plugin", name, "panic", v) },
	}
	if info.usesRedis {
		if err = write("pluginapi/internal/bridge/bridge.go", bridgeSource); err != nil {
			return err
		}
		if err = write("pluginapi/redis/redis.go", redisSource+fmt.Sprintf("const namespace = %q\n", p.Name)); err != nil {
			return err
		}
		opts.Modes = map[string]vm.Mode{redisBridgePath: vm.ModeNative}
	}
	program, err := vm.Load(opts, pluginPath)
	if err != nil {
		return err
	}
	p.program = program
	p.entry = info.entry
	p.argTypes = info.argTypes
	p.Parameters = info.Parameters
	p.ReturnType = info.ReturnType
	// In-flight rules may retain the old plugin after replacement or rollback.
	// Release VM resources only once the last owner has gone away.
	runtime.AddCleanup(p, func(prog *vm.Plugin) { _ = prog.Close() }, program)
	return nil
}

// CloseTest releases the isolated VM after a manual test. Registered plugins
// can still be referenced by running rules or restored on rollback.
func (p *Plugin) CloseTest() {
	if p.IsTestMode && p.program != nil {
		_ = p.program.Close()
	}
}

// VM.Call accepts nil as the zero value and can silently reinterpret numbers.
// Restore the old reflect.Call boundary for HUB event types before running Eval.
var scalarTypes = map[types.BasicKind]reflect.Type{
	types.Bool: reflect.TypeFor[bool](), types.String: reflect.TypeFor[string](),
	types.Int: reflect.TypeFor[int](), types.Int8: reflect.TypeFor[int8](),
	types.Int16: reflect.TypeFor[int16](), types.Int32: reflect.TypeFor[int32](), types.Int64: reflect.TypeFor[int64](),
	types.Uint: reflect.TypeFor[uint](), types.Uint8: reflect.TypeFor[uint8](),
	types.Uint16: reflect.TypeFor[uint16](), types.Uint32: reflect.TypeFor[uint32](), types.Uint64: reflect.TypeFor[uint64](),
	types.Uintptr: reflect.TypeFor[uintptr](), types.Float32: reflect.TypeFor[float32](), types.Float64: reflect.TypeFor[float64](),
	types.Complex64: reflect.TypeFor[complex64](), types.Complex128: reflect.TypeFor[complex128](),
}

func hostArgType(t types.Type) reflect.Type {
	switch t := types.Unalias(t).(type) {
	case *types.Basic:
		return scalarTypes[t.Kind()]
	case *types.Interface:
		if t.Empty() {
			return reflect.TypeFor[any]()
		}
	case *types.Slice:
		if elem := hostArgType(t.Elem()); elem != nil {
			return reflect.SliceOf(elem)
		}
	case *types.Map:
		if key, elem := hostArgType(t.Key()), hostArgType(t.Elem()); key != nil && elem != nil {
			return reflect.MapOf(key, elem)
		}
	}
	return nil // The VM handles plugin-defined and other non-event types.
}

func (p *Plugin) prepareArgs(args []any) ([]any, error) {
	n := len(p.argTypes)
	variadic := p.entry != "Eval"
	if variadic {
		n--
		if len(args) < n {
			return nil, fmt.Errorf("Eval expects at least %d arguments", n)
		}
	} else if len(args) != n {
		return nil, fmt.Errorf("Eval expects %d arguments, got %d", n, len(args))
	}
	for i, arg := range args {
		index := min(i, n)
		want := p.argTypes[index]
		if arg == nil || (want != nil && !reflect.TypeOf(arg).AssignableTo(want)) {
			return nil, fmt.Errorf("Eval argument %d expects %s, got %T", i+1, strings.TrimPrefix(p.Parameters[index].Type, "..."), arg)
		}
	}
	if !variadic {
		return args, nil
	}
	elem := p.argTypes[n]
	if elem == reflect.TypeFor[any]() {
		return append(args[:n:n], args[n:]), nil
	}
	if len(args) == n {
		return append(args[:n:n], nil), nil
	}
	if elem == nil {
		elem = reflect.TypeOf(args[n])
	}
	tail := reflect.MakeSlice(reflect.SliceOf(elem), len(args)-n, len(args)-n)
	for j, a := range args[n:] {
		tail.Index(j).Set(reflect.ValueOf(a))
	}
	return append(args[:n:n], tail.Interface()), nil
}

func (p *Plugin) callYaegi(ctx context.Context, kind string, args []any) (value any, ok bool, err error) {
	defer func() {
		if v := recover(); v != nil {
			value = nil
			ok = false
			err = fmt.Errorf("plugin execution panicked: %v", v)
		}
		if err != nil {
			logger.PluginError("plugin returned error", "plugin", p.Name, "error", err)
		}
		p.RecordInvocation(err == nil)
		runtime.KeepAlive(p)
	}()
	if p.program == nil || p.ReturnType != kind {
		return nil, false, fmt.Errorf("plugin %s has no %s Eval", p.Name, kind)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err = ctx.Err(); err != nil {
		return nil, false, err
	}
	args, err = p.prepareArgs(args)
	if err != nil {
		return nil, false, err
	}
	out, err := p.program.Call(ctx, p.entry, args...)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		return nil, false, err
	}
	if len(out) == 3 {
		value, err = out[0].Interface()
		if err != nil {
			return nil, false, err
		}
		out = out[1:]
	}
	if len(out) != 2 {
		return nil, false, fmt.Errorf("invalid Eval result count")
	}
	flag, err := out[0].Interface()
	if err != nil {
		return nil, false, err
	}
	issue, err := out[1].Interface()
	if err != nil {
		return nil, false, err
	}
	if issue != nil {
		return value, flag.(bool), issue.(error)
	}
	return value, flag.(bool), nil
}
