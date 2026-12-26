//go:build integration

package httpapi

import (
	"flag"
	"fmt"
)

// permCheckAfterRun is the permission meta-test (NFR-PERM-001, CON-OPS-005),
// run by TestMain after every test (storetest.MainAfter). It is skipped when
// a test failed or when -run, -skip or -list limit the tests, because a partial run
// proves nothing about the others. It needs no test order, so -shuffle does
// not matter.
func permCheckAfterRun(code int) int {
	if code != 0 {
		return code
	}
	for _, name := range []string{"test.run", "test.skip", "test.list"} {
		if f := flag.Lookup(name); f != nil && f.Value.String() != "" {
			return code
		}
	}
	permRecMu.Lock()
	defer permRecMu.Unlock()
	missing := permMissing(appImplemented, permRecDenials)
	for _, m := range missing {
		fmt.Printf("--- FAIL: permission meta-test (NFR-PERM-001, CON-OPS-005): operation %s\n", m)
	}
	if len(missing) > 0 {
		fmt.Println("FAIL")
		return 1
	}
	return code
}
