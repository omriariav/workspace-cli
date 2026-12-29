package cmd

import (
	"slices"
	"testing"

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
	*flags = *local

	var restore []func()
	flags.VisitAll(func(f *pflag.Flag) {
		changed := f.Changed
		value := f.Value.String()
		reset := func() error { return f.Value.Set(value) }
		if sv, ok := f.Value.(pflag.SliceValue); ok {
			// Set would append and may parse embedded commas as separators.
			values := slices.Clone(sv.GetSlice())
			reset = func() error { return sv.Replace(slices.Clone(values)) }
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
	})
	return func() {
		restoreFlags()
		*flags = *local
	}
}

// isolateConfig gives tests that change Viper (including via Cobra's global
// initConfig hook) a fresh config. Keep the original maps and flag bindings
// intact for the next test. Like the shared commands, this is for serial tests.
func isolateConfig(t *testing.T) {
	t.Helper()
	v := viper.GetViper()
	original, file, loadErr := *v, cfgFile, configLoadErr
	*v = *viper.New()
	cfgFile, configLoadErr = "", nil
	t.Cleanup(func() {
		*v, cfgFile, configLoadErr = original, file, loadErr
	})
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
