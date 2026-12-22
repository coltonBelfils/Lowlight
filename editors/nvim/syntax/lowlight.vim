" Vim syntax file
" Language: Lowlight
" Maintainer: Lowlight Team
" Latest Revision: 2026

if exists("b:current_syntax")
  finish
endif

" Comments & Documentation
syn match   lowlightLineComment      "//.*$" contains=@Spell,lowlightTodo,lowlightDocHeading,lowlightDocLink
syn region  lowlightBlockComment     start="/\*" end="\*/" contains=@Spell,lowlightTodo,lowlightDocHeading,lowlightDocLink
syn keyword lowlightTodo             contained TODO FIXME XXX NOTE TIP IMPORTANT WARNING CAUTION
syn match   lowlightDocHeading       contained "#\s\+\(Arguments\|Returns\|Errors\|Panics\|Examples\|Safety\|Complexity\|Notes\?\)\>"
syn match   lowlightDocLink          contained "\[`[^`]\+`\]"

" Keywords
syn keyword lowlightKeyword          bind const comptime define distinct struct enum interface as import extern
syn keyword lowlightKeyword          let if else match when for while in next own unpack
syn keyword lowlightKeyword          unsafe packed test func
" `fn` (a function that captures nothing) and `cl` (a closure) start function literals and types
syn keyword lowlightFuncKeyword      fn cl
syn keyword lowlightSelf             self
" Contextual keywords: `define Name result [...]`, a match / result chain's `default` arm,
" and its `default panic` terminal arm.
syn match   lowlightKeyword          "\(\<define\s\+\h\w*\(\[[^]]*\]\)\?\s\+\)\@<=result\>"
syn match   lowlightKeyword          "^\s*\zsdefault\>\ze\s*\(:\|\h\)"
syn match   lowlightKeyword          "\<default\s\+\zspanic\>\ze\s*\((\)\@!"

" Result identifiers (`cfg!`) and optional identifiers (`user?`)
syn match   lowlightResultIdent      "\<\h\w*!\(=\)\@!"
syn match   lowlightOptionalIdent    "\<\h\w*?\([?.]\)\@!"

" Attributes
syn match   lowlightAttribute        "@[A-Za-z_][A-Za-z0-9_]*"

" Logical Operators
syn keyword lowlightOperatorWord     and or not

" Built-in Types
syn keyword lowlightType             int i8 i16 i32 i64 u8 u16 u32 u64
syn keyword lowlightType             float f32 f64 bool char string
syn keyword lowlightType             Arena ptr ref void never Self
" Prelude interfaces (operators, loops, interpolation, and `@derive` arguments)
syn keyword lowlightInterface        Plain Sendable Shareable
syn keyword lowlightInterface        Printable Copyable Drop Equatable Comparable Hashable Addable AddAssignable
syn keyword lowlightInterface        Iterator Iterable Collectable Indexable KeyIndexable Containable

" Built-in Literals
syn keyword lowlightBoolean          true false
syn keyword lowlightConstant         none

" Built-in Functions & Intrinsics
syn keyword lowlightBuiltin          print println eprint eprintln assert panic exit parse_int parse_float
syn keyword lowlightBuiltin          sqrt abs min max read_file write_file args
syn keyword lowlightBuiltin          caller_location caller_file caller_line caller_col variant_index make_variant
syn keyword lowlightIntrinsic        alloc_raw realloc_raw free_raw null_ptr is_null
syn keyword lowlightIntrinsic        addr_of ptr_add ptr_read ptr_write ptr_cast ptr_addr copy_bytes zero_bytes alloc_uninit fill_bytes syscall ref_from_ptr view_from_ptr
syn keyword lowlightIntrinsic        atomic_load atomic_store atomic_swap atomic_add atomic_sub atomic_and atomic_or atomic_xor atomic_min atomic_max atomic_compare_exchange atomic_fence
syn match   lowlightIntrinsic        "\<comp\.\(TARGET\|embed_str\|embed_bytes\|type_name\|kind_of\|fields_of\|variants_of\|elems_of\|underlying_of\|attrs_of\|implements\|compile_error\|log\)\>"
syn match   lowlightIntrinsic        "\<type\.\(size_of\|align_of\|is_plain\)\>"
syn keyword lowlightNamespace        comp type
hi def link lowlightNamespace        Type

" Operators & Punctuation
syn match   lowlightOperator         "[+#]\["
syn match   lowlightOperator         "<-"
syn match   lowlightOperator         "?\."
syn match   lowlightOperator         "??"
syn match   lowlightOperator         "->"
syn match   lowlightOperator         "[-+*%/!=<>&|^~]"

" Number Literals
syn match   lowlightNumber           "\<[0-9][0-9_]*\>"
syn match   lowlightNumber           "\<0x[0-9a-fA-F_]\+\>"
syn match   lowlightNumber           "\<0b[01_]\+\>"
syn match   lowlightFloat            "\<[0-9][0-9_]*\.[0-9][0-9_]*\([eE][+-]\?[0-9_]\+\)\?\>"

" Character Literals
syn match   lowlightCharacter        "'[^'\\]'"
syn match   lowlightCharacter        "'\\\(x[0-9a-fA-F]\{2}\|u{[0-9a-fA-F]\+}\|[nrt0\\'\"]\)'"

" String Literals & Interpolation
syn region  lowlightString           start=+"+ skip=+\\"+ end=+"+ contains=lowlightEscape,lowlightInterpolation
syn region  lowlightBacktickString   start=+`+ skip=+\\`+ end=+`+ contains=lowlightBacktickEscape,lowlightInterpolation
syn match   lowlightEscape           contained "\\\(x[0-9a-fA-F]\{2}\|u{[0-9a-fA-F]\+}\|[nrt0\\'"$]\)"
syn match   lowlightBacktickEscape   contained "\\[`$]"
syn match   lowlightInterpolation    contained "\$[a-zA-Z_][a-zA-Z0-9_]*"
syn region  lowlightInterpolation    contained matchgroup=lowlightInterpDelim start="\${" end="}" contains=TOP

hi def link lowlightLineComment      Comment
hi def link lowlightBlockComment     Comment
hi def link lowlightTodo             Todo
hi def link lowlightDocHeading       Title
hi def link lowlightDocLink          Underlined
hi def link lowlightKeyword          Keyword
hi def link lowlightSelf             Keyword
hi def link lowlightFuncKeyword      StorageClass
hi def link lowlightInterface        Type
hi def link lowlightResultIdent      Identifier
hi def link lowlightOptionalIdent    Identifier
hi def link lowlightAttribute        PreProc
hi def link lowlightOperatorWord     Operator
hi def link lowlightType             Type
hi def link lowlightBoolean          Boolean
hi def link lowlightConstant         Constant
hi def link lowlightBuiltin          Function
hi def link lowlightIntrinsic        Function
hi def link lowlightOperator         Operator
hi def link lowlightNumber           Number
hi def link lowlightFloat            Float
hi def link lowlightCharacter        Character
hi def link lowlightString           String
hi def link lowlightBacktickString   String
hi def link lowlightEscape           SpecialChar
hi def link lowlightBacktickEscape   SpecialChar
hi def link lowlightInterpolation    Special
hi def link lowlightInterpDelim      Delimiter

let b:current_syntax = "lowlight"
