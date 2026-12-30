// Package lazyre defers compiling fixed regular expressions until their first use.
package lazyre

import (
	"regexp"
	"sync"
)

// Regexp is a fixed pattern. Construct it with New and do not copy it.
type Regexp struct {
	pattern string
	once    sync.Once
	re      *regexp.Regexp
}

// Keep the common case of registration free of slice growth during startup.
var (
	regMu   sync.Mutex
	regInit [256]*Regexp
	regN    int
	regMore []*Regexp
)

// New registers a pattern without compiling it. Like regexp.MustCompile,
// matching panics on invalid input; use CheckAll in tests to catch bad patterns.
func New(pattern string) *Regexp {
	r := &Regexp{pattern: pattern}
	regMu.Lock()
	if regN < len(regInit) {
		regInit[regN] = r
	} else {
		regMore = append(regMore, r)
	}
	regN++
	regMu.Unlock()
	return r
}

// CheckAll compiles each registered pattern independently, without warming the
// caches, and returns the number checked and all compilation errors.
func CheckAll() (int, []error) {
	regMu.Lock()
	registered := make([]*Regexp, 0, regN)
	registered = append(registered, regInit[:min(regN, len(regInit))]...)
	registered = append(registered, regMore...)
	regMu.Unlock()
	return len(registered), compileCheck(registered)
}

func compileCheck(registered []*Regexp) []error {
	var errs []error
	for _, r := range registered {
		if _, err := regexp.Compile(r.pattern); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

func (r *Regexp) compiled() *regexp.Regexp {
	r.once.Do(func() { r.re = regexp.MustCompile(r.pattern) })
	return r.re
}

func (r *Regexp) String() string            { return r.pattern }
func (r *Regexp) Match(b []byte) bool       { return r.compiled().Match(b) }
func (r *Regexp) MatchString(s string) bool { return r.compiled().MatchString(s) }
func (r *Regexp) FindString(s string) string {
	return r.compiled().FindString(s)
}
func (r *Regexp) FindSubmatch(b []byte) [][]byte {
	return r.compiled().FindSubmatch(b)
}
func (r *Regexp) FindStringSubmatch(s string) []string {
	return r.compiled().FindStringSubmatch(s)
}
func (r *Regexp) FindStringSubmatchIndex(s string) []int {
	return r.compiled().FindStringSubmatchIndex(s)
}
func (r *Regexp) FindAll(b []byte, n int) [][]byte {
	return r.compiled().FindAll(b, n)
}
func (r *Regexp) FindAllIndex(b []byte, n int) [][]int {
	return r.compiled().FindAllIndex(b, n)
}
func (r *Regexp) FindAllString(s string, n int) []string {
	return r.compiled().FindAllString(s, n)
}
func (r *Regexp) FindAllSubmatch(b []byte, n int) [][][]byte {
	return r.compiled().FindAllSubmatch(b, n)
}
func (r *Regexp) FindAllStringSubmatch(s string, n int) [][]string {
	return r.compiled().FindAllStringSubmatch(s, n)
}
func (r *Regexp) ReplaceAllString(s, repl string) string {
	return r.compiled().ReplaceAllString(s, repl)
}
func (r *Regexp) ReplaceAllStringFunc(s string, repl func(string) string) string {
	return r.compiled().ReplaceAllStringFunc(s, repl)
}
