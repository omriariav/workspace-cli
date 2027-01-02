package cmd

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/omriariav/workspace-cli/internal/config"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

// isolateFlags restores a shared command's flags even after a fatal assertion.
// The returned function also lets table tests reset between cases.
func isolateFlags(t *testing.T, flags *pflag.FlagSet) func() {
	t.Helper()
	// Keep parsing and Visit bookkeeping local to the test. Reuse the actual
	// flags so bindings (including Viper's) still see the test values.
	original := *flags
	local := pflag.NewFlagSet("test", pflag.ContinueOnError)
	local.AddFlagSet(flags)

	var restore []func()
	local.VisitAll(func(f *pflag.Flag) {
		changed := f.Changed
		value := f.Value.String()
		reset := func() error { return f.Value.Set(value) }
		if sv, ok := f.Value.(pflag.SliceValue); ok {
			// Replace restores the bound slice, but pflag also remembers
			// whether Set should replace the default or append. Snapshot
			// the whole parser without accessing its private fields.
			ptr := reflect.ValueOf(sv)
			if ptr.Kind() != reflect.Pointer || ptr.IsNil() {
				t.Fatalf("cannot snapshot --%s: expected a pointer, got %T", f.Name, sv)
			}
			parser := ptr.Elem()
			saved := reflect.New(parser.Type()).Elem()
			saved.Set(parser)
			values := slices.Clone(sv.GetSlice())
			reset = func() error {
				parser.Set(saved)
				return sv.Replace(slices.Clone(values))
			}
		}
		restore = append(restore, func() {
			if err := reset(); err != nil {
				t.Errorf("restore --%s: %v", f.Name, err)
			}
			f.Changed = changed
		})
	})
	restoreFlags := func() {
		for _, fn := range restore {
			fn()
		}
	}
	t.Cleanup(func() {
		restoreFlags()
		*flags = original
		compiledOutput = nil
	})
	*flags = *local
	return func() {
		restoreFlags()
		*flags = *local
	}
}

// isolateConfig gives serial tests fresh CLI defaults and flag bindings.
// As in the CLI, initConfig handles config files and environment lookup.
// Tests that set a bound flag must also call isolateFlags on its flag set.
func isolateConfig(t *testing.T) {
	t.Helper()
	v := viper.GetViper()
	original, file, loadErr := *v, cfgFile, configLoadErr
	*v = *viper.New()
	cfgFile, configLoadErr = "", nil
	t.Cleanup(func() {
		*v, cfgFile, configLoadErr = original, file, loadErr
	})

	// Keep these bindings in sync with root.go, auth.go and search.go.
	config.SetDefaults()
	for key, flag := range map[string]*pflag.Flag{
		"format":           rootCmd.PersistentFlags().Lookup("format"),
		"client_id":        loginCmd.Flags().Lookup("client-id"),
		"client_secret":    loginCmd.Flags().Lookup("client-secret"),
		"search_api_key":   searchCmd.Flags().Lookup("api-key"),
		"search_engine_id": searchCmd.Flags().Lookup("engine-id"),
	} {
		if err := v.BindPFlag(key, flag); err != nil {
			t.Fatalf("bind %s: %v", key, err)
		}
	}
}

func TestIsolateFlags(t *testing.T) {
	flags := pflag.NewFlagSet("example", pflag.ContinueOnError)
	title := flags.String("title", "original", "")
	ranges := flags.StringArray("ranges", nil, "")
	labels := flags.StringSlice("labels", nil, "")
	if err := flags.Set("labels", "one,two"); err != nil {
		t.Fatal(err)
	}

	t.Run("mutate", func(t *testing.T) {
		isolateFlags(t, flags)
		if err := flags.Parse([]string{"--title=", "--ranges=A1,B2", "--ranges=C3", "--labels=three"}); err != nil {
			t.Fatal(err)
		}
		if !flags.Changed("title") || *title != "" || len(*ranges) != 2 || len(*labels) != 3 {
			t.Fatal("test flags did not reach the bound variables")
		}
	})

	if *title != "original" || flags.Changed("title") || len(*ranges) != 0 || flags.Changed("ranges") {
		t.Errorf("flags leaked after cleanup: title %q, ranges %v", *title, *ranges)
	}
	if !slices.Equal(*labels, []string{"one", "two"}) || !flags.Changed("labels") || flags.NFlag() != 1 {
		t.Errorf("lost prior flag state: labels %v, changed flags %d", *labels, flags.NFlag())
	}
}

func TestIsolateFlagsResetsSliceDefaults(t *testing.T) {
	flags := pflag.NewFlagSet("example", pflag.ContinueOnError)
	labels := flags.StringSlice("labels", []string{"default"}, "")
	ranges := flags.StringArray("ranges", []string{"default"}, "")
	parse := func(t *testing.T) {
		t.Helper()
		if !slices.Equal(*labels, []string{"default"}) || !slices.Equal(*ranges, []string{"default"}) {
			t.Errorf("missing defaults before parse: labels %v, ranges %v", *labels, *ranges)
		}
		if err := flags.Parse([]string{"--labels=a,b", "--ranges=A1,B2"}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(*labels, []string{"a", "b"}) || !slices.Equal(*ranges, []string{"A1,B2"}) {
			t.Errorf("first use must replace defaults: labels %v, ranges %v", *labels, *ranges)
		}
	}

	t.Run("reset between cases", func(t *testing.T) {
		reset := isolateFlags(t, flags)
		for range 2 {
			parse(t)
			reset()
			if flags.Parsed() || flags.NFlag() != 0 || flags.Changed("labels") || flags.Changed("ranges") {
				t.Error("reset left flag parsing state behind")
			}
		}
		parse(t)
	})
	parse(t)
}

func TestIsolateConfig(t *testing.T) {
	isolateConfig(t)
	flags := rootCmd.PersistentFlags()
	isolateFlags(t, flags)
	viper.Set("test_key", "outer")
	cfgFile = "outer.yaml"
	outerErr := errors.New("outer")
	configLoadErr = outerErr

	t.Run("fresh CLI bindings", func(t *testing.T) {
		isolateConfig(t)
		if cfgFile != "" || configLoadErr != nil || viper.IsSet("test_key") {
			t.Fatal("outer config leaked into the isolated test")
		}
		if got := GetFormat(); got != "json" {
			t.Errorf("default format = %q, want json", got)
		}
		if err := flags.Set("format", "yaml"); err != nil {
			t.Fatal(err)
		}
		if got := GetFormat(); got != "yaml" {
			t.Errorf("bound format = %q, want yaml", got)
		}
		viper.Set("test_key", "inner")
		cfgFile, configLoadErr = "inner.yaml", errors.New("inner")
	})

	if cfgFile != "outer.yaml" || configLoadErr != outerErr || viper.GetString("test_key") != "outer" {
		t.Error("outer config was not restored")
	}
	if err := flags.Set("format", "text"); err != nil {
		t.Fatal(err)
	}
	if got := GetFormat(); got != "text" {
		t.Errorf("restored format binding = %q, want text", got)
	}
}
