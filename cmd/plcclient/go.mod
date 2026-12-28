module test

go 1.27.5

require github.com/PeterZerlauth/TwinCAT v0.0.0-20261228195431-ce80ebf897fc

// Test against the local library, not the pinned
// pseudo-version: plcclient must exercise current code.
replace github.com/PeterZerlauth/TwinCAT => ../..
