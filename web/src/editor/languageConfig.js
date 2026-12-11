export function configureEditorLanguages(languages) {
  const { Indent, IndentOutdent } = languages.IndentAction
  const xmlOpen = /<(root|rule|checklist|iterator|sequence|event|check|threshold|append|modify|mask|plugin|del|condition)\b(?:[^<>"']|"[^"]*"|'[^']*')*?(?<!\/)>(?!.*<\/\1\s*>)\s*$/
  const xmlClose = /^\s*<\/\w+\s*>/
  // Angle brackets delimit a tag, while an XML element determines its indentation.
  languages.setLanguageConfiguration('xml', {
    comments: { blockComment: ['<!--', '-->'] },
    brackets: [['<', '>']],
    autoClosingPairs: [
      { open: '<', close: '>', notIn: ['string', 'comment'] },
      { open: '"', close: '"', notIn: ['string', 'comment'] },
      { open: "'", close: "'", notIn: ['string', 'comment'] },
    ],
    indentationRules: {
      increaseIndentPattern: xmlOpen,
      decreaseIndentPattern: xmlClose,
    },
    onEnterRules: [
      { beforeText: xmlOpen, afterText: xmlClose, action: { indentAction: IndentOutdent } },
      { beforeText: xmlOpen, action: { indentAction: Indent } },
      // A multiline opening tag can end with a final attribute on its own line.
      { beforeText: /^\s*[\w:-]+\s*=.*(?<!\/)>\s*$/, afterText: xmlClose, action: { indentAction: IndentOutdent } },
    ],
  })

  const delimiters = [['{', '}'], ['[', ']'], ['(', ')']]
  const quotes = ['"', "'"].map(quote => ({ open: quote, close: quote, notIn: ['string', 'comment'] }))
  const pairs = brackets => brackets.map(([open, close]) => ({ open, close, notIn: ['string', 'comment'] }))
  languages.setLanguageConfiguration('yaml', {
    wordPattern: /[\w$.-]+/g,
    comments: { lineComment: '#' },
    brackets: delimiters.slice(0, 2),
    autoClosingPairs: [...pairs(delimiters.slice(0, 2)), ...quotes],
    indentationRules: {
      increaseIndentPattern: /^\s*[\w-]+:[ \t]*(?:[|>][1-9+-]{0,2}[ \t]*)?(?:#.*)?$/,
      decreaseIndentPattern: /^\s*[}\]]/,
    },
  })

  languages.setLanguageConfiguration('go', {
    comments: { lineComment: '//', blockComment: ['/*', '*/'] },
    brackets: delimiters,
    autoClosingPairs: [...pairs(delimiters), ...quotes, { open: '`', close: '`', notIn: ['string', 'comment'] }],
    indentationRules: {
      increaseIndentPattern: /(?:\{[^}"']*|\([^)"']*|\[[^\]"']*|^\s*(?:case\b.*|default)\s*:)$/,
      decreaseIndentPattern: /^\s*(?:[})\]]|(?:case\b.*|default)\s*:)/,
    },
  })
}
