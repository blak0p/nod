package runner

import "context"

// prepareSudo is completed in T3; without a password it changes nothing.
func prepareSudo(_ context.Context, password string) (func(), []string, error) {
	return func() {}, nil, nil
}
