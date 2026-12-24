package dev.lowlight.intellij.syntax

import com.intellij.lexer.LexerBase
import com.intellij.psi.TokenType
import com.intellij.psi.tree.IElementType

/**
 * Lightweight, allocation-conscious Lexer for instant syntax highlighting, brace matching,
 * comment toggling, and quote handling in JetBrains editors prior to LSP SemanticTokens.
 */
class LowlightLexer : LexerBase() {
    private var buffer: CharSequence = ""
    private var endOffset: Int = 0
    private var tokenStart: Int = 0
    private var tokenEnd: Int = 0
    private var tokenType: IElementType? = null

    companion object {
        private val KEYWORDS = setOf(
            "let", "bind", "const", "comptime", "define", "distinct", "struct", "enum", "interface",
            "if", "else", "for", "while", "in", "match", "when", "func",
            "none", "true", "false", "self", "Self", "own",
            "and", "or", "not", "as", "unsafe", "extern", "unpack", "import",
            "fn", "cl"
        )

        private val PRIMITIVES = setOf(
            "int", "i8", "i16", "i32", "i64", "u8", "u16", "u32", "u64",
            "float", "f32", "f64", "bool", "char", "string", "void", "never",
            "Arena", "Ref", "SliceRef"
        )

        private val INTERFACES = setOf(
            "Plain", "Sendable", "Shareable", "Printable", "Copyable", "Drop", "Equatable", "Comparable",
            "Hashable", "Addable", "AddAssignable", "Iterator", "Iterable",
            "Collectable", "Indexable", "KeyIndexable", "Containable", "Pointer", "PlaceIndexable", "Stable"
        )

        private val BUILTINS = setOf(
            "print", "println", "eprint", "eprintln", "panic", "assert", "exit",
            "parse_int", "parse_float", "sqrt", "abs", "min", "max",
            "read_file", "write_file", "args",
            "caller_location", "caller_file", "caller_line", "caller_col",
            "variant_index", "make_variant"
        )

        private val COMP_MEMBERS = setOf(
            "TARGET", "embed_str", "embed_bytes", "type_name", "kind_of",
            "fields_of", "variants_of", "elems_of", "underlying_of",
            "attrs_of", "implements", "compile_error", "log"
        )

        private val TYPE_MEMBERS = setOf(
            "size_of", "align_of", "is_plain"
        )

        private val SCOPED_REST = Regex("""^(?:\([\w\s,?]*\))?\s+(?!(?:and|or|as|in)\b)(?:[A-Za-z_?\[#&(]|\+\[)""")
        private val NEXT_REST = Regex("""^\s*(?:[A-Za-z_]\w*\s*)?<-""")
        private val LOCK_REST = Regex("""^\(&?[A-Za-z_]\w*[?!]?\s+in\b""")
        private val AFTER_DEFINE = Regex("""^\s*define\s+$""")
    }

    override fun start(buffer: CharSequence, startOffset: Int, endOffset: Int, initialState: Int) {
        this.buffer = buffer
        this.endOffset = endOffset
        this.tokenStart = startOffset
        this.tokenEnd = startOffset
        this.tokenType = null
        advance()
    }

    override fun getState(): Int = 0
    override fun getTokenType(): IElementType? = tokenType
    override fun getTokenStart(): Int = tokenStart
    override fun getTokenEnd(): Int = tokenEnd
    override fun getBufferSequence(): CharSequence = buffer
    override fun getBufferEnd(): Int = endOffset

    override fun advance() {
        if (tokenEnd >= endOffset) {
            tokenStart = endOffset
            tokenEnd = endOffset
            tokenType = null
            return
        }

        tokenStart = tokenEnd
        val pos = tokenStart
        val ch = buffer[pos]

        // Whitespace
        if (ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n') {
            var p = pos + 1
            while (p < endOffset && buffer[p].let { it == ' ' || it == '\t' || it == '\r' || it == '\n' }) {
                p++
            }
            tokenEnd = p
            tokenType = TokenType.WHITE_SPACE
            return
        }

        // Single-line comment
        if (ch == '/' && pos + 1 < endOffset && buffer[pos + 1] == '/') {
            var p = pos + 2
            while (p < endOffset && buffer[p] != '\n') p++
            tokenEnd = p
            tokenType = LowlightTokenTypes.LINE_COMMENT
            return
        }

        // Multi-line comment
        if (ch == '/' && pos + 1 < endOffset && buffer[pos + 1] == '*') {
            var p = pos + 2
            while (p < endOffset) {
                if (buffer[p] == '*' && p + 1 < endOffset && buffer[p + 1] == '/') {
                    p += 2
                    break
                }
                p++
            }
            tokenEnd = p
            tokenType = LowlightTokenTypes.BLOCK_COMMENT
            return
        }

        // Strings ("..." and `...`)
        if (ch == '"' || ch == '`') {
            tokenEnd = scanString(pos, ch)
            tokenType = LowlightTokenTypes.STRING
            return
        }

        // Char literal
        if (ch == '\'') {
            var p = pos + 1
            while (p < endOffset && buffer[p] != '\n') {
                if (buffer[p] == '\\' && p + 1 < endOffset) {
                    p += 2
                    continue
                }
                if (buffer[p] == '\'') {
                    p++
                    break
                }
                p++
            }
            tokenEnd = p
            tokenType = LowlightTokenTypes.CHAR
            return
        }

        // Attributes (@test, @must_use, ...)
        if (ch == '@') {
            var p = pos + 1
            while (p < endOffset && isIdentPart(buffer[p])) p++
            tokenEnd = p
            tokenType = if (p > pos + 1) LowlightTokenTypes.ATTRIBUTE else LowlightTokenTypes.OPERATOR
            return
        }

        // Numbers
        if (ch in '0'..'9') {
            tokenEnd = scanNumber(pos)
            tokenType = LowlightTokenTypes.NUMBER
            return
        }

        // Identifiers / Keywords / Builtins / Optional idents
        if (isIdentStart(ch)) {
            var p = pos + 1
            while (p < endOffset && isIdentPart(buffer[p])) p++
            val word = buffer.subSequence(pos, p).toString()
            if (p < endOffset && buffer[p] == '?' && (p + 1 >= endOffset || (buffer[p + 1] != '?' && buffer[p + 1] != '.'))) {
                tokenEnd = p + 1
                tokenType = LowlightTokenTypes.OPTIONAL_IDENT
                return
            }
            if (p < endOffset && buffer[p] == '!' && (p + 1 >= endOffset || buffer[p + 1] != '=')) {
                tokenEnd = p + 1
                tokenType = LowlightTokenTypes.RESULT_IDENT
                return
            }
            tokenEnd = p
            val precededByCompDot = pos >= 5 && buffer[pos - 1] == '.' && buffer.subSequence(pos - 5, pos - 1).toString() == "comp" &&
                (pos == 5 || !isIdentPart(buffer[pos - 6]))
            val precededByTypeDot = pos >= 5 && buffer[pos - 1] == '.' && buffer.subSequence(pos - 5, pos - 1).toString() == "type" &&
                (pos == 5 || !isIdentPart(buffer[pos - 6]))
            val precededByRawDot = pos >= 4 && buffer.subSequence(pos - 4, pos).toString() == "raw." &&
                (pos == 4 || !isIdentPart(buffer[pos - 5]))
            val followedByDot = p < endOffset && buffer[p] == '.'
            tokenType = when {
                word in KEYWORDS -> LowlightTokenTypes.KEYWORD
                word == "result" && precededByDefineName(pos) -> LowlightTokenTypes.KEYWORD
                word == "default" && isDefaultArm(p) -> LowlightTokenTypes.KEYWORD
                word == "panic" && isDefaultPanic(pos, p) -> LowlightTokenTypes.KEYWORD
                word == "scoped" && isFollowedBy(SCOPED_REST, p) -> LowlightTokenTypes.KEYWORD
                word == "next" && isFollowedBy(NEXT_REST, p) -> LowlightTokenTypes.KEYWORD
                word == "lock" && !isMember(pos) && isFollowedBy(LOCK_REST, p) -> LowlightTokenTypes.KEYWORD
                word == "timeout" && isLockTimeout(pos, p) -> LowlightTokenTypes.KEYWORD
                word == "packed" && AFTER_DEFINE.matches(buffer.subSequence(lastLineStart(pos), pos)) -> LowlightTokenTypes.KEYWORD
                (word == "comp" || word == "type") && followedByDot -> LowlightTokenTypes.PRIMITIVE_TYPE
                precededByCompDot && word in COMP_MEMBERS -> LowlightTokenTypes.BUILTIN_FUNC
                precededByTypeDot && word in TYPE_MEMBERS -> LowlightTokenTypes.BUILTIN_FUNC
                word in PRIMITIVES || word == "Ptr" && precededByRawDot -> LowlightTokenTypes.PRIMITIVE_TYPE
                word in INTERFACES -> LowlightTokenTypes.INTERFACE_TYPE
                word in BUILTINS -> LowlightTokenTypes.BUILTIN_FUNC
                word[0].isUpperCase() -> LowlightTokenTypes.TYPE_IDENT
                else -> LowlightTokenTypes.IDENTIFIER
            }
            return
        }

        // Multi-char operators & delimiters
        if (pos + 1 < endOffset) {
            val next = buffer[pos + 1]
            when {
                ch == '<' && next == '-' -> {
                    tokenEnd = pos + 2; tokenType = LowlightTokenTypes.UNWIND_OP; return
                }
                ch == '+' && next == '[' -> {
                    tokenEnd = pos + 2; tokenType = LowlightTokenTypes.PLUS_BRACKET; return
                }
                ch == '#' && next == '[' -> {
                    tokenEnd = pos + 2; tokenType = LowlightTokenTypes.HASH_BRACKET; return
                }
                ch == '.' && next == '.' -> {
                    tokenEnd = if (pos + 2 < endOffset && buffer[pos + 2] == '=') pos + 3 else pos + 2
                    tokenType = LowlightTokenTypes.OPERATOR
                    return
                }
                (ch == '?' && (next == '?' || next == '.')) ||
                    (ch in charArrayOf('=', '!', '<', '>', '+', '-', '*', '/', '%', '&', '|', '^') && next == '=') ||
                    (ch == '<' && next == '<') ||
                    (ch == '>' && next == '>') -> {
                    val len = if ((ch == '<' && next == '<' || ch == '>' && next == '>') && pos + 2 < endOffset && buffer[pos + 2] == '=') 3 else 2
                    tokenEnd = pos + len
                    tokenType = LowlightTokenTypes.OPERATOR
                    return
                }
            }
        }

        when (ch) {
            '{' -> { tokenEnd = pos + 1; tokenType = LowlightTokenTypes.LBRACE }
            '}' -> { tokenEnd = pos + 1; tokenType = LowlightTokenTypes.RBRACE }
            '(' -> { tokenEnd = pos + 1; tokenType = LowlightTokenTypes.LPAREN }
            ')' -> { tokenEnd = pos + 1; tokenType = LowlightTokenTypes.RPAREN }
            '[' -> { tokenEnd = pos + 1; tokenType = LowlightTokenTypes.LBRACKET }
            ']' -> { tokenEnd = pos + 1; tokenType = LowlightTokenTypes.RBRACKET }
            ',' -> { tokenEnd = pos + 1; tokenType = LowlightTokenTypes.COMMA }
            ':' -> { tokenEnd = pos + 1; tokenType = LowlightTokenTypes.COLON }
            ';' -> { tokenEnd = pos + 1; tokenType = LowlightTokenTypes.SEMI }
            '.' -> { tokenEnd = pos + 1; tokenType = LowlightTokenTypes.DOT }
            '+', '-', '*', '/', '%', '=', '<', '>', '!', '&', '|', '^', '~', '?' -> {
                tokenEnd = pos + 1
                tokenType = LowlightTokenTypes.OPERATOR
            }
            else -> {
                tokenEnd = pos + 1
                tokenType = LowlightTokenTypes.BAD_CHARACTER
            }
        }
    }

    private fun scanString(start: Int, quote: Char): Int {
        var p = start + 1
        while (p < endOffset) {
            val c = buffer[p]
            // In a backtick string, a backslash only escapes a backtick or a dollar sign.
            if (c == '\\' && p + 1 < endOffset && (quote == '"' || buffer[p + 1] == '`' || buffer[p + 1] == '$')) {
                p += 2
                continue
            }
            if (c == quote) {
                return p + 1
            }
            if (quote == '"' && c == '\n') {
                return p
            }
            p++
        }
        return p
    }

    private fun scanNumber(start: Int): Int {
        var p = start
        if (p + 1 < endOffset && buffer[p] == '0' && (buffer[p + 1] == 'x' || buffer[p + 1] == 'X' || buffer[p + 1] == 'b' || buffer[p + 1] == 'B')) {
            p += 2
            while (p < endOffset && (buffer[p].isLetterOrDigit() || buffer[p] == '_')) p++
            return p
        }
        while (p < endOffset && (buffer[p] in '0'..'9' || buffer[p] == '_')) p++
        if (p + 1 < endOffset && buffer[p] == '.' && buffer[p + 1] in '0'..'9') {
            p++
            while (p < endOffset && (buffer[p] in '0'..'9' || buffer[p] == '_')) p++
        }
        if (p < endOffset && (buffer[p] == 'e' || buffer[p] == 'E')) {
            p++
            if (p < endOffset && (buffer[p] == '+' || buffer[p] == '-')) p++
            while (p < endOffset && (buffer[p] in '0'..'9' || buffer[p] == '_')) p++
        }
        return p
    }

    private fun isIdentStart(ch: Char): Boolean = ch == '_' || ch in 'a'..'z' || ch in 'A'..'Z'
    private fun isIdentPart(ch: Char): Boolean = isIdentStart(ch) || ch in '0'..'9'

    // `result` is a keyword only in `define Name[...] result [...]`.
    private fun precededByDefineName(pos: Int): Boolean {
        val lineStart = lastLineStart(pos)
        val before = buffer.subSequence(lineStart, pos).toString()
        return Regex("""^\s*define\s+[A-Za-z_][A-Za-z0-9_]*(\[[^\]]*\])?\s+$""").matches(before)
    }

    // `default` starts a terminal `match` / result chain arm: `default:`, `default panic`, `default X(...):`.
    private fun isDefaultArm(end: Int): Boolean {
        val lineStart = lastLineStart(end)
        if (buffer.subSequence(lineStart, end - "default".length).isNotBlank()) return false
        var p = end
        while (p < endOffset && (buffer[p] == ' ' || buffer[p] == '\t')) p++
        return p < endOffset && (buffer[p] == ':' || isIdentStart(buffer[p]))
    }

    // Words that are keywords only before certain text, and names elsewhere:
    // - `scoped` before a type or a variable's name: `let scoped x`, `fn(...) scoped T`,
    //   `scoped(a, b) T`, `f: scoped cl()`, `define V scoped struct`
    // - `next` in `next <-` and `next outer <-`
    // - `lock` in `lock(&v in m):`
    private fun isFollowedBy(rest: Regex, end: Int): Boolean =
        rest.containsMatchIn(buffer.subSequence(end, minOf(endOffset, end + 200)))

    private fun isMember(pos: Int): Boolean = pos > 0 && buffer[pos - 1] == '.'

    // `timeout` in `lock(v in m) when(...) timeout(d):`.
    private fun isLockTimeout(pos: Int, end: Int): Boolean =
        pos >= 2 && buffer[pos - 1] == ' ' && buffer[pos - 2] == ')' && end < endOffset && buffer[end] == '('

    // `panic` in a result chain's `default panic` arm (not a `panic(...)` call).
    private fun isDefaultPanic(pos: Int, end: Int): Boolean {
        val before = buffer.subSequence(lastLineStart(pos), pos).toString()
        if (!Regex("""^\s*default\s+$""").matches(before)) return false
        var p = end
        while (p < endOffset && (buffer[p] == ' ' || buffer[p] == '\t')) p++
        return p >= endOffset || buffer[p] != '('
    }

    private fun lastLineStart(pos: Int): Int {
        var p = pos
        while (p > 0 && buffer[p - 1] != '\n') p--
        return p
    }
}
