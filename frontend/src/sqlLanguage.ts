type Monaco = typeof import('monaco-editor')

export const dialect = 'nexus-sql'
const keywords = ('CREATE TABLE DROP SHOW TABLES DESCRIBE INSERT INTO VALUES SELECT FROM WHERE AND OR ORDER BY ASC DESC LIMIT UPDATE SET DELETE PRIMARY KEY COUNT INT INTEGER FLOAT TEXT BOOLEAN BOOL TRUE FALSE NULL').split(' ')
const reserved = new Set(keywords)
const clauses = new Set(['FROM', 'WHERE', 'ORDER', 'LIMIT', 'VALUES', 'SET', 'AND', 'OR'])
const tokens = /--[^\n]*|'(?:''|[^'])*'|[\p{L}_][\p{L}\p{Nd}_]*|\d+(?:\.\d+)?|<>|!=|<=|>=|[(),;*=<>-]|\s+|./gu

// Stop on incomplete strings or unknown syntax. Quoted text and line
// comments must survive formatting byte-for-byte.
export function formatSQL(source: string): string {
  let output = ''
  let previous = ''
  for (const [token] of source.matchAll(tokens)) {
    if (/^\s+$/u.test(token)) continue
    if (token === "'" || !/^(?:--|'|[\p{L}\p{Nd}_(),;*=<>-]|!=)/u.test(token)) return source
    const word = reserved.has(token.toUpperCase()) ? token.toUpperCase() : token
    let separator = ' '
    if (!previous) separator = ''
    else if (previous.startsWith('--') || previous === ';' || (clauses.has(word) && !(word === 'FROM' && previous === 'DELETE'))) separator = '\n'
    else if ([',', ';', ')'].includes(word) || previous === '(' || (previous === 'COUNT' && word === '(') || (previous === '-' && /^\d/.test(word))) separator = ''
    output += separator + word
    previous = word
  }
  return output
}

export function registerDialect(monaco: Monaco) {
  if (monaco.languages.getLanguages().some(language => language.id === dialect)) return
  monaco.languages.register({ id: dialect })
  monaco.languages.setMonarchTokensProvider(dialect, {
    ignoreCase: true, unicode: true, keywords,
    tokenizer: {
      root: [
        [/--.*$/, 'comment'], [/'/, 'string', '@literal'],
        [/[\p{L}_][\p{L}\p{Nd}_]*/u, { cases: { '@keywords': 'keyword', '@default': 'identifier' } }],
        [/\d+(?:\.\d+)?/, 'number'], [/[(),;]/, 'delimiter'], [/[<>=!*-]+/, 'operator'],
      ],
      literal: [[/[^']+/, 'string'], [/''/, 'string.escape'], [/'/, 'string', '@pop']],
    },
  })
  monaco.languages.setLanguageConfiguration(dialect, {
    comments: { lineComment: '--' }, brackets: [['(', ')']],
    autoClosingPairs: [{open:'(',close:')'}, {open:"'",close:"'",notIn:['string','comment']}],
  })
  monaco.languages.registerDocumentFormattingEditProvider(dialect, {
    provideDocumentFormattingEdits(model) {
      const text = formatSQL(model.getValue())
      return text === model.getValue() ? [] : [{ range: model.getFullModelRange(), text }]
    },
  })
}

export function registerSuggestions(monaco: Monaco, schema: () => { tables: string[]; columns: string[] }) {
  return monaco.languages.registerCompletionItemProvider(dialect, {
    provideCompletionItems(model, position) {
      const word = model.getWordUntilPosition(position)
      const range = new monaco.Range(position.lineNumber, word.startColumn, position.lineNumber, word.endColumn)
      const kind = monaco.languages.CompletionItemKind
      const { tables, columns } = schema()
      return { suggestions: [
        ...tables.map(label => ({label, range, kind:kind.Struct, detail:'Table', insertText:label})),
        ...columns.map(label => ({label, range, kind:kind.Field, detail:'Column', insertText:label})),
        ...keywords.map(label => ({label, range, kind:kind.Keyword, detail:'NexusDB SQL', insertText:label})),
      ] }
    },
  })
}
