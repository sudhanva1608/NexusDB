# NexusDB query language (current subset)

This document describes the syntax currently accepted by `internal/parser`.
Keywords are case-insensitive. Identifiers are case-preserved by the lexer and
normalized to lowercase by the executor. Strings use single quotes; escape a
quote by doubling it (`'Rahul''s'`). `--` starts a line comment. One statement
per call is accepted, with an optional trailing semicolon.

```ebnf
statement       = create | drop | show | describe | insert | select | update | delete ;
create          = "CREATE" "TABLE" identifier "(" column { "," column } [ "," primary ] ")" ;
column          = identifier type [ "PRIMARY" "KEY" ] ;
primary         = "PRIMARY" "KEY" "(" identifier ")" ;
type            = "INT" | "FLOAT" | "TEXT" | "BOOLEAN" ;
drop            = "DROP" "TABLE" identifier ;
show            = "SHOW" "TABLES" ;
describe        = "DESCRIBE" identifier ;
insert          = "INSERT" "INTO" identifier [ "(" identifier { "," identifier } ")" ]
                  "VALUES" "(" literal { "," literal } ")" ;
select          = "SELECT" ( "*" | identifier { "," identifier } | "COUNT" "(" "*" ")" )
                  "FROM" identifier [ where ] [ order ] [ limit ] ;
update          = "UPDATE" identifier "SET" assignment { "," assignment } [ where ] ;
assignment      = identifier "=" literal ;
delete          = "DELETE" "FROM" identifier [ where ] ;
where           = "WHERE" expression ;
expression      = conjunction { "OR" conjunction } ;
conjunction     = comparison { "AND" comparison } ;
comparison      = identifier compare-op literal | "(" expression ")" ;
compare-op      = "=" | "!=" | "<>" | "<" | "<=" | ">" | ">=" ;
order           = "ORDER" "BY" identifier [ "ASC" | "DESC" ] ;
limit           = "LIMIT" integer ;
literal         = [ "-" ] ( integer | float | string ) | "TRUE" | "FALSE" | "NULL" ;
```

`AND` binds more tightly than `OR`. Parentheses group boolean conditions.
`CREATE TABLE` must ultimately define exactly one primary key; the parser
accepts the declaration and the executor validates it. INSERT may omit its
column list, in which case values follow schema order. No joins, transactions,
secondary indexes, `IS NULL`, or multi-statement input are supported. Unknown
syntax is returned as a location-aware error rather than ignored.

The executor accepts `column = NULL` and `column != NULL` as explicit null
comparisons in this prototype. It is not full SQL NULL three-valued logic.
