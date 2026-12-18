// Package restart implements `agentapi restart`: the Tendyard instances running on
// this machine restart in place (SIGUSR2) with the program they were
// started as, which an update may have replaced, and it waits until they
// serve again.
package restart
