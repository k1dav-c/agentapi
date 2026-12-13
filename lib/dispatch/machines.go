package dispatch

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// Whether a run's AgentAPI is on its machine (sameMachine) is asked of
// every summary the hub reads of it and every task event: a DNS lookup each
// time would wait up to lookupTimeout on the hub's goroutines. machines
// keeps each answer for a while, an answer of one machine longer than one
// of two (a name that resolves later counts soon), and asks DNS once for
// all who want an answer meanwhile.

const (
	// sameMachineTTL and otherMachineTTL are how long an answer counts.
	sameMachineTTL  = time.Minute
	otherMachineTTL = 10 * time.Second
	// lookupTimeout bounds a lookup of both names.
	lookupTimeout = 5 * time.Second
	// maxMachineAnswers bounds the answers kept: past it, those that
	// expired go, then all.
	maxMachineAnswers = 1024
)

// machines keeps sameMachine's answers by the pair of host names.
type machines struct {
	lookup func(ctx context.Context, host string) []netip.Addr
	now    func() time.Time

	mu      sync.Mutex
	answers map[[2]string]*machineAnswer
}

// machineAnswer is an answer, valid until; done closes once it is known.
type machineAnswer struct {
	same  bool
	until time.Time
	done  chan struct{}
}

func newMachines(now func() time.Time) *machines {
	return &machines{lookup: lookupHost, now: now, answers: map[[2]string]*machineAnswer{}}
}

// same reports whether the URLs a and b name one machine: the same host,
// or names with an address in common.
func (m *machines) same(ctx context.Context, a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil || ua.Hostname() == "" || ub.Hostname() == "" {
		return false
	}
	hostA, hostB := strings.ToLower(ua.Hostname()), strings.ToLower(ub.Hostname())
	if hostA == hostB {
		return true
	}
	_, errA = netip.ParseAddr(hostA)
	_, errB = netip.ParseAddr(hostB)
	if errA == nil && errB == nil {
		// Two addresses: no lookup to keep.
		return sameAddrs(m.lookup(ctx, hostA), m.lookup(ctx, hostB))
	}
	key := [2]string{hostA, hostB}
	now := m.now()
	m.mu.Lock()
	answer, ok := m.answers[key]
	if ok {
		select {
		case <-answer.done:
			if now.Before(answer.until) {
				m.mu.Unlock()
				return answer.same
			}
			// Out of date: looked up again below.
		default:
			// Being looked up: wait for it.
			m.mu.Unlock()
			select {
			case <-answer.done:
				return answer.same
			case <-ctx.Done():
				return false
			}
		}
	}
	if len(m.answers) >= maxMachineAnswers {
		m.pruneLocked(now)
	}
	answer = &machineAnswer{done: make(chan struct{})}
	m.answers[key] = answer
	m.mu.Unlock()

	// Not the caller's context alone: those who wait for the answer share
	// it. A lookup cut short isn't kept.
	lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lookupTimeout)
	defer cancel()
	same := sameAddrs(m.lookup(lookupCtx, hostA), m.lookup(lookupCtx, hostB))
	ttl := otherMachineTTL
	if same {
		ttl = sameMachineTTL
	}
	m.mu.Lock()
	answer.same, answer.until = same, m.now().Add(ttl)
	close(answer.done)
	m.mu.Unlock()
	return same
}

// pruneLocked drops the answers that expired, and all of them if that
// leaves too many. m.mu is held.
func (m *machines) pruneLocked(now time.Time) {
	for key, answer := range m.answers {
		select {
		case <-answer.done:
			if !now.Before(answer.until) {
				delete(m.answers, key)
			}
		default:
		}
	}
	if len(m.answers) >= maxMachineAnswers {
		for key, answer := range m.answers {
			select {
			case <-answer.done:
				delete(m.answers, key)
			default:
			}
		}
	}
}

// sameAddrs reports whether the lists have an address in common.
func sameAddrs(a, b []netip.Addr) bool {
	for _, x := range a {
		if slices.Contains(b, x) {
			return true
		}
	}
	return false
}

// lookupHost is host's addresses: an IP address itself, else what DNS
// answers; none when it doesn't.
func lookupHost(ctx context.Context, host string) []netip.Addr {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip.Unmap()}
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil
	}
	for i, ip := range ips {
		ips[i] = ip.Unmap()
	}
	return ips
}
