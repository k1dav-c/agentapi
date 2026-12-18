// Command changelog is the Release workflow's tool for CHANGELOG.md:
//
//	changelog notes CHANGELOG.md
//	    prints the entries under "## Unreleased" (nothing when there are none)
//	changelog release -at <CHANGELOG.md at the released commit> -version X.Y.Z CHANGELOG.md
//	    moves the entries released then under "## vX.Y.Z", in place
package main
