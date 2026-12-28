" SPDX-License-Identifier: LGPL-3.0-only
" SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
"
" Vim syntax file for the Jennifer programming language (.j).
" See editors/README.md for installation.

if exists("b:current_syntax")
  finish
endif

let s:cpo_save = &cpo
set cpo&vim

" Operators. Defined before the comments: at the same position the later item
" wins, so `/*` still starts a comment rather than a `/` operator.
syn match   jenniferOperator "//\|<<\|>>\|<=\|>=\|==\|!=\|\.\.\.\=\|[-+*/%&|^~<>=]"

" Comments: # line, /* */ block (block comments nest in Jennifer), and /** */
" docblocks with @tags. Directives are highlighted inside their comment, as
" the interpreter reads them (later items win at the same start):
" - a comment that is only `lint-disable:` or `lint-disable-file:` and IDs;
"   one that starts so but is malformed is no directive and hides an
"   embedded one;
" - an embedded ` # lint-disable: IDs` ending a comment (not `-file`);
" - a pragma line, `# pragma-jennifer-<key> : <value>`, key 1 to 32 letters.
" `## lint-disable:` is a plain comment.
let s:ids = '[ \t,]*L\d\{3}\%([ \t,]\+L\d\{3}\)*[ \t,]*$'
syn match   jenniferComment "#.*$" contains=jenniferEmbeddedDirective,@Spell
syn match   jenniferComment "#[ \t]*lint-disable\%(-file\)\=:.*$" contains=@Spell
execute 'syn match jenniferComment "#[ \t]*lint-disable\%(-file\)\=:' . s:ids . '" contains=jenniferDirective'
execute 'syn match jenniferEmbeddedDirective contained transparent "\%( \)\@1<=# lint-disable:' . s:ids . '" contains=jenniferDirective'
syn match   jenniferComment "^[ \t]*\zs#[ \t]*pragma-jennifer-\a\{1,32}[ \t]*:[ \t]*\S.*$" contains=jenniferDirective
syn match   jenniferDirective contained "\%(#[ \t]*\)\@20<=\%(pragma-jennifer-\a\+\|lint-disable\%(-file\)\=\)\ze[ \t]*:"
unlet s:ids
syn region  jenniferBlockComment matchgroup=jenniferBlockComment start="/\*" end="\*/" contains=jenniferBlockComment,@Spell
syn region  jenniferDocComment matchgroup=jenniferDocComment start="/\*\*/\@!" end="\*/" contains=jenniferBlockComment,jenniferDocTag,@Spell
syn match   jenniferDocTag contained "\s\zs@\l\+\>"

" Strings: double-quoted is cooked (escapes processed, `{expr}` interpolation
" slots highlighted as embedded code); single-quoted is raw (backslashes are
" literal, no escapes and no interpolation, ends at the next ').
syn match   jenniferBadEscape contained "\\."
syn match   jenniferEscape contained "\\\%([nrt\\\"'0{}]\|u\x\{4}\|U\x\{8}\)"
" A bare } is a lex error; a literal brace is written \}.
syn match   jenniferBadBrace contained "}"
" A slot holds one expression, which may contain strings of either kind and
" nested braces for a map literal.
syn cluster jenniferExpr contains=jenniferVariable,jenniferUserConstant,jenniferTypeName,jenniferConstant,jenniferNumber,jenniferFloat,jenniferString,jenniferRawString,jenniferKeyword,jenniferControl,jenniferOperator,jenniferOperatorWord,jenniferBuiltin,jenniferType,jenniferNamespace,jenniferFunction,jenniferDot,jenniferInterpBraces
syn region  jenniferInterpBraces contained transparent start=+{+ end=+}+ contains=@jenniferExpr
syn region  jenniferInterp contained matchgroup=jenniferInterpDelim start=+{+ end=+}+ contains=@jenniferExpr
syn region  jenniferString start=+"+ skip=+\\\\\|\\"+ end=+"+ contains=jenniferBadEscape,jenniferEscape,jenniferInterp,jenniferBadBrace
syn region  jenniferRawString start=+'+ end=+'+

" Numbers: hex, octal, binary, integer, float (with _ separators).
syn match   jenniferNumber "\<0[xX]\x\%(_\=\x\)*\>"
syn match   jenniferNumber "\<0[oO]\o\%(_\=\o\)*\>"
syn match   jenniferNumber "\<0[bB][01]\%(_\=[01]\)*\>"
syn match   jenniferNumber "\<\d\%(_\=\d\)*\>"
" After the integer form, so it wins on `1.5` and `1e10`.
syn match   jenniferFloat  "\<\d\%(_\=\d\)*\%(\.\d\%(_\=\d\)*\%([eE][+-]\=\d\+\)\=\|[eE][+-]\=\d\+\)\>"

" CamelCase struct, enum and variant names, then UPPER_CASE constants (the
" later definition wins on a name both match, such as `PI`).
syn match   jenniferTypeName "\<[A-Z][A-Za-z0-9]*\>"
syn match   jenniferUserConstant "\<[A-Z][A-Z0-9]*\%(_[A-Z][A-Z0-9]*\)*\>"

" Variables: $ sigil.
syn match   jenniferVariable "\$[A-Za-z][A-Za-z0-9]*"

" Bare function call. Defined before the keywords so `if (` and `len(` stay
" keywords.
syn match   jenniferFunction "\<[a-z][A-Za-z0-9]*\ze\s*("

" Keywords. They are matches rather than `syn keyword` so a keyword-spelled
" name stays a name as a field (`to as Point`, `Written{bytes: 0}`) or as a
" prefix (`task.wait`); see jenniferDot for the name after a `.`.
let s:kw_pre = '\<\%('
let s:kw_post = '\)\>\%(\s*:\|\s\+as\>\|\.\a\)\@!'
function! s:Keywords(group, words) abort
  execute 'syn match ' . a:group . ' "' . s:kw_pre . join(split(a:words), '\|') . s:kw_post . '"'
endfunction
call s:Keywords('jenniferControl', 'if elseif else while for in repeat until match when break continue return exit try catch throw defer errdefer spawn')
call s:Keywords('jenniferKeyword', 'export def const func struct enum use include import as of to init')
call s:Keywords('jenniferOperatorWord', 'and or not')
call s:Keywords('jenniferBuiltin', 'len')
call s:Keywords('jenniferType', 'int float string bool bytes list map task')
call s:Keywords('jenniferConstant', 'true false null')
delfunction s:Keywords
" `channel` is a type only in `channel of T`.
syn match   jenniferType "\<channel\>\ze\s\+of\>"

" Namespaces: a library or module prefix (`io.printf`, `task.wait`), the
" library after `use` (even `use task;`), and an alias (`use strings as str;`,
" `import "x.j" as x;`). Defined after the keywords, so they win on `use task;`.
syn match   jenniferNamespace "\<[a-z][A-Za-z0-9]*\ze\.\a"
syn match   jenniferNamespace "\%(\<use\s\+\)\@20<=[a-z][A-Za-z0-9]*"
syn match   jenniferNamespace "\%(\<as\s\+\)\@20<=\%(\%(int\|float\|string\|bool\|bytes\|list\|map\|task\|func\|null\|true\|false\)\>\)\@![a-z][A-Za-z0-9]*\ze\s*;"
" After `as`, `null` is a type: `def x as null;`, `func f() as null {`.
syn match   jenniferType "\%(\<as\s\+\)\@20<=null\>"

" The name after a `.` is never a keyword (`strings.repeat`, `json.map`,
" `$e.to`). The `..` range operator is matched first, so it never gets here.
syn match   jenniferDot "\.\ze\a" nextgroup=jenniferMemberFunction,jenniferMemberConstant,jenniferMemberType,jenniferMember
syn match   jenniferMember contained "[a-z][A-Za-z0-9]*"
syn match   jenniferMemberType contained "[A-Z][A-Za-z0-9]*\>"
syn match   jenniferMemberConstant contained "[A-Z][A-Z0-9]*\%(_[A-Z][A-Z0-9]*\)*\>"
syn match   jenniferMemberFunction contained "[A-Za-z][A-Za-z0-9_]*\ze\s*("

" Raw strings and block comments can span many lines; sync from the top so a
" line deep inside one is never mistaken for code.
syn sync fromstart

hi def link jenniferComment         Comment
hi def link jenniferBlockComment    Comment
hi def link jenniferDocComment      Comment
hi def link jenniferDocTag          SpecialComment
hi def link jenniferDirective       PreProc
hi def link jenniferString          String
hi def link jenniferRawString       String
hi def link jenniferEscape          SpecialChar
hi def link jenniferBadEscape       Error
hi def link jenniferBadBrace        Error
hi def link jenniferInterpDelim     Special
hi def link jenniferNumber          Number
hi def link jenniferFloat           Float
hi def link jenniferControl         Statement
hi def link jenniferKeyword         Keyword
hi def link jenniferOperator        Operator
hi def link jenniferOperatorWord    Operator
hi def link jenniferBuiltin         Function
hi def link jenniferType            Type
hi def link jenniferTypeName        Type
hi def link jenniferMemberType      Type
hi def link jenniferConstant        Constant
hi def link jenniferUserConstant    Constant
hi def link jenniferMemberConstant  Constant
hi def link jenniferVariable        Identifier
hi def link jenniferNamespace       Include
hi def link jenniferFunction        Function
hi def link jenniferMemberFunction  Function

let b:current_syntax = "jennifer"

let &cpo = s:cpo_save
unlet s:cpo_save
