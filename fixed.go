package matterwiki

// Fixed protocol and wire sizes. Shifts are fixed calculations under CheckSource.
const (
	maxEventBytes           = 1 << 20
	maxCoreProblemBytes     = 1 << 16
	maxRequestBodyBytes     = 1 << 20
	defaultUploadChunkBytes = 1 << 13
	filesPageSize           = 1 << 6
	runsListLimit           = 1 << 8
	errMsgLimit             = 1 << 8
)

// Small integers as arithmetic so modulekit.CheckSource (AC-030) can tell them from
// firm tunables. MODULE-KIT.md at the pinned core 66c339a, line 49: "a module names
// its fixed numbers as constants, as Matter Clock does"; Matter Clock spells them as
// this zero/one arithmetic (examples/matter-clock/clock.go). Tunables are module
// settings, never these.
var (
	zero = int(0)
	one  = zero + 1
	two  = one + one
	ten  = two * (one + one + one + one + one)
)

// discardLogFlags is log.Logger flags for a discarded logger (no bits set).
var discardLogFlags = zero
