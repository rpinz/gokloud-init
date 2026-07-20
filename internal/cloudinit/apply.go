package cloudinit

import "github.com/rpinz/gokloud-init/internal/netbootstrap"

func Apply(opts Options) (Result, error) {
	opts = withDefaults(opts)
	if err := applyPersistedHostname(opts); err != nil {
		return Result{}, err
	}
	if err := applyPersistedTimezone(opts); err != nil {
		return Result{}, err
	}

	lock, err := acquireStateLock(opts.StateDir)
	if err != nil {
		return Result{}, err
	}
	defer releaseStateLock(lock)

	seed, err := netbootstrap.DiscoverSeed(netbootstrap.Options{
		SeedDir:          opts.SeedDir,
		CIDATADir:        opts.CIDATADir,
		CIDATADevicePath: opts.CIDATADevicePath,
	})
	if err != nil {
		return Result{}, err
	}
	if seed == nil {
		return Result{}, nil
	}
	defer func() {
		_ = seed.Close()
	}()

	doc, err := parseUserData(seed.Dir)
	if err != nil {
		return Result{}, err
	}
	if doc == nil {
		return Result{Source: seed.Source}, nil
	}

	result := Result{Source: seed.Source}
	ctx := NewModuleContext(opts, *doc, &result)
	if err := runModuleHandlers(ctx, defaultModuleHandlers()); err != nil {
		return Result{}, err
	}

	return result, nil
}
