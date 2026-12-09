// Package service holds the application logic. Each service depends only on the
// small interfaces it declares (ports), implemented by internal/store and the
// adapters, so it can be tested with fakes and knows nothing about HTTP.
package service

import "time"

// now is the clock of the services; tests may replace it.
var now = time.Now
