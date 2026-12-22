package orgmcp_types

import (
	"github.com/p3rtang/org-mcp/utils/option"
	"strings"
)

type TagList []string

func TagListFromString(str string) option.Option[TagList] {
	if len(str) < 3 || !strings.HasPrefix(str, ":") || !strings.HasSuffix(str, ":") {
		return option.None[TagList]()
	}

	raw := strings.Split(str[1:len(str)-1], ":")
	list := make(TagList, 0, len(raw))
	for _, tag := range raw {
		if tag == "" || strings.ContainsAny(tag, " \t\r\n,") {
			return option.None[TagList]()
		}
		list = append(list, tag)
	}
	return option.Some(list)
}

func (tl TagList) Render(builder *strings.Builder) {
	builder.WriteRune(':')

	for _, tag := range tl {
		builder.WriteString(tag)
		builder.WriteRune(':')
	}
}
