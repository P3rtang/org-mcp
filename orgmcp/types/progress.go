package orgmcp_types

import (
	"fmt"
	"github.com/p3rtang/org-mcp/utils/option"
	"strconv"
	"strings"
)

type Progress struct {
	Total    int
	Complete int
	done     option.Option[bool]
}

func NewProgress(done option.Option[bool]) Progress {
	return Progress{done: done}
}

func ProgressFromString(str string) option.Option[Progress] {
	if len(str) < 5 || !strings.HasPrefix(str, "[") || !strings.HasSuffix(str, "]") {
		return option.None[Progress]()
	}

	parts := strings.Split(str[1:len(str)-1], "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return option.None[Progress]()
	}

	complete, completeErr := strconv.Atoi(parts[0])
	total, totalErr := strconv.Atoi(parts[1])
	if completeErr != nil || totalErr != nil || complete < 0 || total < 0 {
		return option.None[Progress]()
	}

	return option.Some(Progress{
		Total:    total,
		Complete: complete,
	})
}

func (p *Progress) Equal(other Progress) bool {
	if p.done.IsSome() && other.done.IsSome() && p.done.Unwrap() != other.done.Unwrap() {
		return false
	}

	return p.Total == other.Total && p.Complete == other.Complete
}

func (p *Progress) Render(builder *strings.Builder) {
	fmt.Fprintf(builder, "[%d/%d]", p.Complete, p.Total)
}

// Prog returns true if the progress is partially complete (at least one but not all).
func (p *Progress) Prog() bool {
	return p.Complete > 0 && p.Complete < p.Total
}

func (p *Progress) Done() bool {
	return p.done.UnwrapOrElse(func() bool { return p.Total == p.Complete })
}
