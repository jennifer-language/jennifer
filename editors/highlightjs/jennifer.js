// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
//
// highlight.js language definition for Jennifer (.j).
// Written to the common highlight.js API (className + contains + hljs.COMMENT)
// so it works on both v10 (mdBook bundles 10.1.1) and v11. Works as a CommonJS
// module (module.exports = factory) and self-registers when a global `hljs` is
// present (e.g. appended to a highlight.js bundle). See editors/README.md.

(function (factory) {
  if (typeof hljs !== "undefined" && hljs.registerLanguage) {
    hljs.registerLanguage("jennifer", factory);
  }
  if (typeof module !== "undefined" && module.exports) {
    module.exports = factory;
  }
})(function (hljs) {
  var KEYWORDS = {
    keyword:
      "export def const func struct enum use include import as of to init " +
      "if elseif else while for in repeat until match when break continue return exit " +
      "try catch throw defer errdefer spawn and or not",
    built_in: "len",
    type: "int float string bool bytes list map task",
    literal: "true false null",
  };

  var VARIABLE = { className: "variable", begin: /\$[A-Za-z][A-Za-z0-9]*/ };

  // UPPER_CASE constant names (MAX, MAX_RETRIES).
  var CONSTANT = {
    className: "symbol",
    begin: /\b[A-Z][A-Z0-9]*(_[A-Z][A-Z0-9]*)*\b/,
  };

  // CamelCase struct, enum and variant names (Point, Shape.Circle, Error).
  var TYPE_NAME = { className: "type", begin: /\b[A-Z][A-Za-z0-9]*\b/ };

  var NUMBER = {
    className: "number",
    variants: [
      { begin: /\b0[xX][0-9a-fA-F](_?[0-9a-fA-F])*\b/ },
      { begin: /\b0[oO][0-7](_?[0-7])*\b/ },
      { begin: /\b0[bB][01](_?[01])*\b/ },
      { begin: /\b[0-9](_?[0-9])*(\.[0-9](_?[0-9])*([eE][+-]?[0-9]+)?|[eE][+-]?[0-9]+)\b/ },
      { begin: /\b[0-9](_?[0-9])*\b/ },
    ],
  };

  // Single-quoted is raw: backslashes are literal and there is no interpolation.
  var STRING_RAW = {
    className: "string",
    begin: /'/,
    end: /'/,
  };

  // The name after a `.` is never a keyword: `strings.repeat(...)`,
  // `json.map()`, `$e.to`, `$s.when`.
  var MEMBER = {
    variants: [
      { className: "title", begin: /(?<=[^.]\.)[A-Za-z][A-Za-z0-9_]*(?=\s*\()/ },
      { className: "symbol", begin: /(?<=[^.]\.)[A-Z][A-Z0-9]*(_[A-Z][A-Z0-9]*)*\b/ },
      { className: "type", begin: /(?<=[^.]\.)[A-Z][A-Za-z0-9]*/ },
      { begin: /(?<=[^.]\.)[a-z][A-Za-z0-9]*/, relevance: 0 },
    ],
  };

  // Namespace prefix in a qualified call: the `io` in `io.printf(...)`, the
  // `task` in `task.wait(...)`.
  var NAMESPACE = {
    className: "built_in",
    begin: /\b[a-z][A-Za-z0-9]*(?=\.[A-Za-z])/,
  };

  // The library after `use` is a namespace, even when it is also a type name
  // (`use task;`), and so is an alias (`use strings as str;`,
  // `import "x.j" as x;`).
  var USE = {
    beginKeywords: "use",
    end: /;/,
    keywords: "use as",
    contains: [{ className: "built_in", begin: /\b(?!as\b)[a-z][A-Za-z0-9]*/ }],
  };
  var ALIAS = {
    className: "built_in",
    begin: /(?<=\bas\s+)(?!(?:int|float|string|bool|bytes|list|map|task|func|null|true|false)\b)[a-z][A-Za-z0-9]*(?=\s*;)/,
  };

  // After `as`, `null` is a type: `def x as null;`, `func f() as null {`.
  var NULL_TYPE = { className: "type", begin: /(?<=\bas\s+)null\b/ };

  var OPERATOR = {
    className: "operator",
    begin: /\/\/|<<|>>|<=|>=|==|!=|\.\.\.?|[-+*\/%&|^~<>=]/,
    relevance: 0,
  };

  // A field or binding name is never a keyword: `to as Point`,
  // `Written{bytes: 0}`.
  var FIELD = {
    begin: /\b[a-z][A-Za-z0-9]*(?=\s*:|\s+as\b)/,
    relevance: 0,
  };

  // A function name immediately before `(`; a keyword before `(` (`if (`,
  // `len(`) stays a keyword.
  var FUNCTION = {
    className: "title",
    begin: new RegExp("\\b(?!(?:" + [KEYWORDS.keyword, KEYWORDS.built_in, KEYWORDS.type, KEYWORDS.literal]
      .join(" ").split(" ").join("|") + ")\\b)[a-z][A-Za-z0-9]*(?=\\s*\\()"),
  };

  // `channel` is a type keyword only in `channel of T`.
  var CHANNEL_TYPE = { className: "type", begin: /\bchannel(?=\s+of\b)/ };

  // Block comments nest; a `/** */` docblock highlights its `@tags`.
  var BLOCK_COMMENT = hljs.COMMENT(/\/\*/, /\*\//, { contains: ["self"] });
  var DOC_COMMENT = hljs.COMMENT(/\/\*\*(?!\/)/, /\*\//, {
    contains: [{ className: "doctag", begin: /(?<=\s)@[a-z]+\b/ }, BLOCK_COMMENT],
  });

  // Directives, as the interpreter reads them. A pragma is a whole line
  // (`# pragma-jennifer-version : >=0.25.0`; honoured only in the header
  // block), key of 1 to 32 letters. A lint directive is a comment holding only
  // `lint-disable:` or `lint-disable-file:` and check IDs, or a
  // ` # lint-disable: IDs` ending another comment (not `-file`); a comment that
  // starts as a directive but is malformed is a plain comment, and so is
  // `## lint-disable:`.
  var LINT_IDS = "[ \\t,]*L[0-9]{3}(?:[ \\t,]+L[0-9]{3})*[ \\t,]*$";
  var PRAGMA = {
    className: "meta",
    begin: /(?<=^[ \t]*)#[ \t]*pragma-jennifer-[a-zA-Z]{1,32}[ \t]*:[ \t]*\S.*$/,
  };
  var LINT_DIRECTIVE = {
    className: "meta",
    begin: new RegExp("#[ \\t]*lint-disable(?:-file)?:" + LINT_IDS),
  };
  var LINT_MALFORMED = hljs.COMMENT(/#(?=[ \t]*lint-disable(?:-file)?:)/, /$/);
  var LINE_COMMENT = hljs.COMMENT("#", "$", {
    contains: [{ className: "meta", begin: new RegExp("(?<= )# lint-disable:" + LINT_IDS) }],
  });

  // Double-quoted is cooked: escape sequences are highlighted and an unescaped
  // `{expr}` is an interpolation slot (rendered as an embedded `subst`). `\{` /
  // `\}` are literal-brace escapes (matched before the slot rule so they do not
  // open a slot). A slot holds one expression, which may contain strings of
  // either kind and a `{...}` map literal.
  var SLOT_CONTENT = [];
  var BRACES = { begin: /\{/, end: /\}/, keywords: KEYWORDS, contains: SLOT_CONTENT };
  var SUBST = { className: "subst", begin: /\{/, end: /\}/, keywords: KEYWORDS, contains: SLOT_CONTENT };
  var STRING_COOKED = {
    className: "string",
    begin: /"/,
    end: /"/,
    contains: [
      { begin: /\\([nrt\\"'0{}]|u[0-9A-Fa-f]{4}|U[0-9A-Fa-f]{8})/ },
      // highlight.js has no error scope: `hljs-invalid` is for a site's CSS.
      { className: "invalid", begin: /\\.?/ },
      SUBST,
      // A bare } is a lex error; a literal brace is written \}.
      { className: "invalid", begin: /\}/ },
    ],
  };
  SLOT_CONTENT.push(STRING_COOKED, STRING_RAW, NUMBER, MEMBER, NULL_TYPE, ALIAS, NAMESPACE,
    FIELD, VARIABLE, CHANNEL_TYPE, CONSTANT, TYPE_NAME, FUNCTION, OPERATOR, BRACES);

  // REPL transcript prompts (`>>> ` input, `... ` continuation) at line
  // start, so a pasted `jennifer repl` session highlights: the prompt shows
  // as meta and the rest of the line is highlighted as Jennifer. Real source
  // never begins a line with these, so this is inert in ordinary code.
  var PROMPT = { className: "meta", begin: /^(>>>|\.\.\.)\s/ };

  return {
    name: "Jennifer",
    aliases: ["j"],
    keywords: KEYWORDS,
    contains: [
      PROMPT,
      { className: "meta", begin: /^#!.*jennifer.*$/, relevance: 10 },
      PRAGMA,
      LINT_DIRECTIVE,
      LINT_MALFORMED,
      LINE_COMMENT,
      DOC_COMMENT,
      BLOCK_COMMENT,
      STRING_COOKED,
      STRING_RAW,
      NUMBER,
      MEMBER,
      USE,
      NULL_TYPE,
      ALIAS,
      NAMESPACE,
      FIELD,
      VARIABLE,
      CHANNEL_TYPE,
      CONSTANT,
      TYPE_NAME,
      FUNCTION,
      OPERATOR,
    ],
  };
});
