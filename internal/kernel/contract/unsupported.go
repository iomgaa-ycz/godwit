package contract

import "fmt"

type Unsupported struct {
	Feature string
}

func (u *Unsupported) Error() string {
	return fmt.Sprintf("target protocol does not support feature %q", u.Feature)
}
