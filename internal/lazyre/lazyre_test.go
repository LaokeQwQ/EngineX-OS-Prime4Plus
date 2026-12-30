package lazyre

import (
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
)

func TestRegexpMethods(t *testing.T) {
	const pattern = `(a)(b?)`
	r, want := New(pattern), regexp.MustCompile(pattern)
	if r.String() != want.String() || r.re != nil {
		t.Fatal("String or New compiled the pattern before use")
	}
	for _, s := range []string{"ab a abc", "xyz"} {
		b := []byte(s)
		for _, c := range []struct {
			method    string
			got, want any
		}{
			{"Match", r.Match(b), want.Match(b)},
			{"MatchString", r.MatchString(s), want.MatchString(s)},
			{"FindString", r.FindString(s), want.FindString(s)},
			{"FindSubmatch", r.FindSubmatch(b), want.FindSubmatch(b)},
			{"FindStringSubmatch", r.FindStringSubmatch(s), want.FindStringSubmatch(s)},
			{"FindStringSubmatchIndex", r.FindStringSubmatchIndex(s), want.FindStringSubmatchIndex(s)},
			{"FindAll", r.FindAll(b, 2), want.FindAll(b, 2)},
			{"FindAllIndex", r.FindAllIndex(b, 2), want.FindAllIndex(b, 2)},
			{"FindAllString", r.FindAllString(s, 2), want.FindAllString(s, 2)},
			{"FindAllSubmatch", r.FindAllSubmatch(b, 2), want.FindAllSubmatch(b, 2)},
			{"FindAllStringSubmatch", r.FindAllStringSubmatch(s, 2), want.FindAllStringSubmatch(s, 2)},
			{"ReplaceAllString", r.ReplaceAllString(s, "$2!"), want.ReplaceAllString(s, "$2!")},
			{"ReplaceAllStringFunc", r.ReplaceAllStringFunc(s, strings.ToUpper), want.ReplaceAllStringFunc(s, strings.ToUpper)},
		} {
			if !reflect.DeepEqual(c.got, c.want) {
				t.Errorf("%s(%q): got %v, want %v", c.method, s, c.got, c.want)
			}
		}
	}
}

func TestConcurrentFirstUse(t *testing.T) {
	r := New(`^first use$`)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if !r.MatchString("first use") {
				t.Error("expected a match")
			}
		}()
	}
	close(start)
	wg.Wait()
}

func TestCheckAll(t *testing.T) {
	r := New(`^[a-z]+$`)
	if n, errs := CheckAll(); n == 0 || len(errs) != 0 || r.re != nil {
		t.Fatalf("CheckAll() = %d, %v; compiled cache: %v", n, errs, r.re)
	}
	if errs := compileCheck([]*Regexp{{pattern: "["}, r, {pattern: "("}}); len(errs) != 2 {
		t.Fatalf("expected both invalid patterns to be reported, got %v", errs)
	}
}
