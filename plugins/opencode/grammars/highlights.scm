; Headings: stars as punctuation, headline text as title.
(headline (stars) @punctuation.special)
(headline (item) @title)

; TODO/DONE keywords (first expr of a headline item).
(item . (expr) @keyword (#eq? @keyword "TODO"))
(item . (expr) @string (#eq? @string "DONE"))

; Priority cookies [#A]
(item . (expr) @keyword (#match? @keyword "^\[#[A-Z]\]$"))

; Tags
(tag_list (tag) @tag)

; Property drawers and properties
(property_drawer) @comment
(property name: (expr) @property)

; Directives (#apply, #+NAME:, ...)
(directive name: (expr) @keyword)

; Comments and drawers
(comment) @comment
(drawer) @comment

; Code blocks
(block) @string

; Lists
(bullet) @punctuation.bracket
(checkbox) @constant

; Timestamps / scheduled dates
(timestamp) @constant

; Tables
(hr) @punctuation.delimiter
(cell (contents . (expr "num") @number .)) @number
