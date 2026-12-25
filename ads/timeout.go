package ads

import "time"

// DefaultTimeout is the per-operation deadline a client starts with (it
// mirrors the C++ tmms default); a client changes it with SetTimeout.
const DefaultTimeout = 5 * time.Second
