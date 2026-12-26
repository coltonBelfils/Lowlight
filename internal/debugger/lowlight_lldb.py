"""Shows Lowlight values in lldb the way Lowlight writes them.

Load it with `command script import`. `lowlight debug` does that for you.

Memory may be uninitialized or freed, so every length is checked before it is used, and a value
that makes no sense is described instead of read.
"""

import functools
import re

import lldb

MAX_TEXT = 200  # bytes of a string shown in a summary
MAX_LEN = 1 << 40  # no real length is larger
NAME = __name__


def unsigned(value, name):
    return value.GetChildMemberWithName(name).GetValueAsUnsigned(0)


def raw(value):
    """value without our own children provider."""
    return value.GetNonSyntheticValue()


def is_moved(value):
    """Whether the value was moved away. The compiler points such a variable at ll_dbg_moved."""
    symbol = raw(value).GetAddress().GetSymbol()
    return symbol.IsValid() and symbol.GetName() == "ll_dbg_moved"


def summary(function):
    """Makes function, which describes a value, a summary provider."""

    @functools.wraps(function)
    def provider(value, _dict):
        return "<moved>" if is_moved(value) else function(value)

    return provider


def quote(text):
    out = []
    for ch in text:
        if ch in '"\\':
            out.append("\\" + ch)
        elif ch == "\n":
            out.append("\\n")
        elif ch == "\t":
            out.append("\\t")
        elif ch == "\r":
            out.append("\\r")
        elif ord(ch) < 0x20 or ord(ch) == 0x7F:
            out.append("\\x%02x" % ord(ch))
        else:
            out.append(ch)
    return '"' + "".join(out) + '"'


def read_string(value):
    """The text of a string value and an error; one of them is None."""
    value = raw(value)
    data, length = unsigned(value, "data"), unsigned(value, "len")
    if length == 0:
        return "", None
    if length > MAX_LEN:
        return None, "<invalid string: len %d>" % length
    error = lldb.SBError()
    content = value.GetProcess().ReadMemory(data, min(length, MAX_TEXT), error)
    if not error.Success() or content is None:
        return None, "<invalid string: cannot read 0x%x>" % data
    text = content.decode("utf-8", "replace")
    if length > MAX_TEXT:
        text = text.rstrip("�") + "…"
    return text, None


@summary
def string_summary(value):
    text, error = read_string(value)
    return error or quote(text)


@summary
def char_summary(value):
    if value.GetType().GetByteSize() != 4:
        return ""  # i8, which C calls char
    code = value.GetValueAsUnsigned(0)
    if code > 0x10FFFF or 0xD800 <= code < 0xE000:
        return "<invalid char 0x%x>" % code
    ch = chr(code)
    return "'%s'" % ("\\'" if ch == "'" else '"' if ch == '"' else quote(ch)[1:-1])


def describe(value):
    """value on one line: its summary, its plain value, or its fields."""
    if not value.IsValid():
        return "?"
    text = value.GetSummary() or value.GetValue()
    if text:
        return text
    parts = []
    is_tuple = (value.GetType().GetName() or "").startswith("+[")
    for i in range(min(value.GetNumChildren(), 6)):
        child = value.GetChildAtIndex(i)
        inner = child.GetSummary() or child.GetValue() or "…"
        parts.append(inner if is_tuple else "%s: %s" % (child.GetName(), inner))
    if value.GetNumChildren() > 6:
        parts.append("…")
    return "%s[%s]" % ("+" if is_tuple else "", ", ".join(parts))


def readable(value, data, count, size):
    """Whether count items of size bytes can be at address data. Only looks at both ends."""
    if count == 0 or size == 0:
        return True
    if data == 0 or count > MAX_LEN or data + count * size >= 1 << 64:
        return False
    for address in (data, data + count * size - 1):
        error = lldb.SBError()
        value.GetProcess().ReadMemory(address, 1, error)
        if not error.Success():
            return False
    return True


class Children:
    """Base of the children providers. Subclasses set self.count in update()."""

    def __init__(self, value, _dict):
        self.value = value
        self.count = 0

    def num_children(self, max_count=None):
        return self.count if max_count is None else min(self.count, max_count)

    def has_children(self):
        return True

    def get_child_index(self, name):
        for i in range(min(self.num_children(), 1000)):
            child = self.get_child_at_index(i)
            if child is not None and child.GetName() == name:
                return i
        return -1


# Lists and views: a data pointer and a length.


def sequence_parts(value):
    """The address, length and element type of a list or view. The address is None for garbage."""
    value = raw(value)
    data, length = value.GetChildMemberWithName("data"), unsigned(value, "len")
    if not data.IsValid():
        data, length = value.GetChildMemberWithName("_data"), unsigned(value, "_len")
    elem = data.GetType().GetPointeeType()
    if not elem.IsValid():  # a raw.Ptr[T] is a typedef
        elem = data.GetType().GetCanonicalType().GetPointeeType()
    address = data.GetValueAsUnsigned(0)
    if not readable(value, address, length, elem.GetByteSize()):
        address = None
    return address, length, elem


@summary
def sequence_summary(value):
    address, length, _elem = sequence_parts(value)
    return "<invalid list: len %d>" % length if address is None else "len %d" % length


class SequenceChildren(Children):
    def update(self):
        self.data, length, self.elem = sequence_parts(self.value)
        self.count = 0 if self.data is None else length
        return False

    def get_child_index(self, name):
        try:
            return int(name.strip("[]"))
        except ValueError:
            return -1

    def get_child_at_index(self, i):
        if not 0 <= i < self.count:
            return None
        address = self.data + i * self.elem.GetByteSize()
        return self.value.CreateValueFromAddress("[%d]" % i, address, self.elem)


# Maps and sets: dense entries in insertion order; removed ones are not alive.


def table_parts(value):
    """The address of the entries, how many are used, how many are alive and their type."""
    value = raw(value)
    entries = value.GetChildMemberWithName("entries")
    used, count = unsigned(value, "ent_len"), unsigned(value, "len")
    entry = entries.GetType().GetCanonicalType().GetPointeeType()
    address = entries.GetValueAsUnsigned(0)
    if count > used or not readable(value, address, used, entry.GetByteSize()):
        address = None
    return address, used, count, entry


@summary
def table_summary(value):
    address, _used, count, _entry = table_parts(value)
    return "<invalid table: len %d>" % count if address is None else "len %d" % count


class TableChildren(Children):
    def update(self):
        self.entries, self.used, count, self.entry = table_parts(self.value)
        self.count = 0 if self.entries is None else count
        self.live = []  # slot numbers found so far
        self.next = 0
        return False

    def slot(self, i):
        address = self.entries + i * self.entry.GetByteSize()
        return self.value.CreateValueFromAddress("entry", address, self.entry)

    def get_child_at_index(self, i):
        while len(self.live) <= i and self.next < self.used:
            alive = self.slot(self.next).GetChildMemberWithName("alive")
            if alive.GetError().Fail():
                break
            if alive.GetValueAsUnsigned(0):
                self.live.append(self.next)
            self.next += 1
        if not 0 <= i < len(self.live):
            return None
        entry = self.slot(self.live[i])
        key, val = entry.GetChildMemberWithName("key"), entry.GetChildMemberWithName("val")
        if val.IsValid():
            return val.Clone("[%s]" % describe(key))
        return key.Clone("[%d]" % i)


# Optionals: `has_value` and `value`, or only `value`, a pointer that may be null.


def optional_payload(value):
    """The value inside an optional, or None."""
    value = raw(value)
    payload, has_value = value.GetChildMemberWithName("value"), value.GetChildMemberWithName("has_value")
    if not has_value.IsValid():
        return payload.Dereference() if payload.GetValueAsUnsigned(0) else None
    return payload if has_value.GetValueAsUnsigned(0) else None


@summary
def optional_summary(value):
    payload = optional_payload(value)
    return "none" if payload is None else describe(payload)


class ForwardChildren(Children):
    """Shows the children of another value as its own."""

    def target(self):
        return None

    def update(self):
        self.inner = self.target()
        self.count = self.inner.GetNumChildren() if self.inner is not None else 0
        return False

    def has_children(self):
        return self.count > 0

    def get_child_at_index(self, i):
        return self.inner.GetChildAtIndex(i) if self.inner is not None else None


class OptionalChildren(ForwardChildren):
    def target(self):
        return optional_payload(self.value)


# Tagged enums and results: `tag`, and a union with one member per payload.


def is_tagged(sbtype, _dict):
    if sbtype.GetNumberOfFields() not in (1, 2):
        return False
    tag = sbtype.GetFieldAtIndex(0)
    return tag.GetName() == "tag" and tag.GetType().GetName() == sbtype.GetName() + ".tag"


def tagged_parts(value):
    value = raw(value)
    tag = value.GetChildMemberWithName("tag")
    payload = value.GetChildMemberWithName("data").GetChildMemberWithName(tag.GetValue() or "")
    return tag, payload if payload.IsValid() else None


@summary
def tagged_summary(value):
    tag, payload = tagged_parts(value)
    name = tag.GetValue() or "<invalid tag>"
    if tag.GetValueAsUnsigned(0) == 0:
        return "<moved>"
    return name if payload is None else "%s(%s)" % (name, describe(payload))


class TaggedChildren(ForwardChildren):
    def target(self):
        return tagged_parts(self.value)[1]


# Closures, functions and interfaces.


def function_at(value, address):
    """The function or symbol at a code address."""
    found = value.GetTarget().ResolveSymbolContextForAddress(
        value.GetTarget().ResolveLoadAddress(address),
        lldb.eSymbolContextFunction | lldb.eSymbolContextSymbol,
    )
    return found.GetFunction(), found.GetSymbol()


def thunk_target(target, name):
    """The function a plain function's closure form calls: `ll_thunk_FUNCTION__TYPE`."""
    name = name[len("ll_thunk_") :]
    end = name.rfind("__")
    while end > 0:
        for found in target.FindFunctions(name[:end], lldb.eFunctionNameTypeFull):
            if found.GetFunction().IsValid():
                return found.GetFunction()
        for found in target.FindSymbols(name[:end]):
            function = found.GetSymbol().GetStartAddress().GetFunction()
            if function.IsValid():
                return function
        end = name.rfind("__", 0, end)
    return None


def describe_code(value, address):
    if address == 0:
        return "<moved>"
    function, symbol = function_at(value, address)
    name = symbol.GetName() or ""
    if name.startswith("ll_thunk_") and (not function.IsValid() or function.GetName() == "wrapper"):
        function = thunk_target(value.GetTarget(), name) or function
    if not function.IsValid():
        return name or "<invalid function 0x%x>" % address
    line = function.GetStartAddress().GetLineEntry()
    name = function.GetName()
    if ".closure at line " in name:  # the location already says the line
        name = name.split(" at line ")[0]
    return "%s at %s:%d" % (name, line.GetFileSpec().GetFilename(), line.GetLine())


@summary
def closure_summary(value):
    value = raw(value)
    entry = value.GetChildMemberWithName("fn")
    return describe_code(value, (entry if entry.IsValid() else value).GetValueAsUnsigned(0))


def is_interface(sbtype, _dict):
    names = [sbtype.GetFieldAtIndex(i).GetName() for i in range(min(sbtype.GetNumberOfFields(), 4))]
    return names == ["data", "vtable", "owned"]


def interface_target(value):
    """The value inside an interface, or None."""
    value = raw(value)
    # The first vtable entry drops the value. The compiler declares that function as returning a
    # pointer to the type of the value.
    error = lldb.SBError()
    drop = value.GetProcess().ReadPointerFromMemory(unsigned(value, "vtable"), error)
    if not error.Success():
        return None
    held = function_at(value, drop)[0].GetType().GetFunctionReturnType().GetPointeeType()
    if not held.IsValid() or held.GetBasicType() == lldb.eBasicTypeVoid:
        return None
    return value.CreateValueFromAddress("value", unsigned(value, "data"), held)


@summary
def interface_summary(value):
    if unsigned(raw(value), "vtable") == 0:
        return "<moved>"
    held = interface_target(value)
    if held is None:
        return "<unknown type>"
    return "%s %s" % (held.GetType().GetName(), describe(held))


class InterfaceChildren(ForwardChildren):
    def target(self):
        return interface_target(self.value)


# Errors.


@summary
def error_summary(value):
    value = raw(value)
    parts = []
    while len(parts) < 5:
        text, error = read_string(value.GetChildMemberWithName("_message"))
        parts.append(error or text)
        cause = optional_payload(value.GetChildMemberWithName("_cause?"))
        if cause is None:
            break
        value = cause
    return quote(": ".join(parts))


@summary
def frame_summary(value):
    value = raw(value)
    text, error = read_string(value.GetChildMemberWithName("_file"))
    return "%s:%d" % (error or text, unsigned(value, "_line"))


# `Ref[T]`: a struct with the address of a T, shown as that T.


def ref_target(value):
    """What a Ref refers to, or None if value isn't one."""
    value = raw(value)
    if not (value.GetTypeName() or "").startswith("Ref[") or value.GetNumChildren() != 1:
        return None
    pointer = value.GetChildMemberWithName("_at")
    return pointer.Dereference() if pointer.IsValid() and pointer.GetValueAsUnsigned(0) else None


@summary
def ref_summary(value):
    target = ref_target(value)
    return "" if target is None else describe(target)


class RefChildren(ForwardChildren):
    def target(self):
        target = ref_target(self.value)
        return raw(self.value) if target is None else shown(target)


# Structs and tuples that may have been moved: an alias of a struct with the same name.


def is_movable(sbtype, _dict):
    return sbtype.IsTypedefType() and sbtype.GetTypedefedType().GetName() == sbtype.GetName() and std_kind(sbtype) is None


@summary
def movable_summary(value):
    return ""


class MovableChildren(ForwardChildren):
    def target(self):
        return None if is_moved(self.value) else raw(self.value)


# Types from std/sync, std/channel, std/collections and Arena. They are matched by name and by their
# exact fields, so a program's own type with the same name keeps the plain struct display.

STD_TYPES = [
    ("atomic", r"^Atomic\[", ["_cell"]),
    ("lock", r"^(Mutex|RwLock)\[", ["_lock", "_state"]),
    ("once_cell", r"^OnceCell\[", ["_once", "_slot"]),
    ("lazy", r"^Lazy\[", ["_cell", "_init"]),
    ("sender", r"^Sender\[", ["_chan"]),
    ("receiver", r"^Receiver\[", ["_chan"]),
    ("arena", r"^Arena$", ["_state"]),
    ("deque", r"^Deque\[", ["_data", "_cap", "_head", "_len"]),
    ("queue", r"^Queue\[", ["_items"]),
    ("priority_queue", r"^PriorityQueue\[", ["_heap", "_order"]),
    ("bitset", r"^BitSet$", ["_words", "_count"]),
    ("btree_map", r"^BTreeMap\[", ["_nodes", "_free", "_root", "_len"]),
    ("interner", r"^StringInterner$", ["_ids", "_names"]),
]
MAX_ITEMS = 10000  # children read from a std container
MAX_DEPTH = 64  # levels of a B-tree


def std_kind(sbtype):
    name = sbtype.GetName() or ""
    if sbtype.IsTypedefType():
        sbtype = sbtype.GetTypedefedType()
    fields = [sbtype.GetFieldAtIndex(i).GetName() for i in range(sbtype.GetNumberOfFields())]
    for kind, pattern, want in STD_TYPES:
        if fields == want and re.match(pattern, name):
            return kind
    return None


def is_std(sbtype, _dict):
    return std_kind(sbtype) is not None


def member(value, name):
    return raw(value).GetChildMemberWithName(name)


def shown(value):
    """value as the formatters show it, with its children provider."""
    value.SetPreferSyntheticValue(True)
    return value


def cell_value(cell):
    """The value a raw.Cell points to, or None."""
    pointer = member(cell, "_p")
    return pointer.Dereference() if pointer.GetValueAsUnsigned(0) else None


def item(sequence, i):
    """Element i of a list, or None."""
    address, length, elem = sequence_parts(sequence)
    if address is None or not 0 <= i < length:
        return None
    return sequence.CreateValueFromAddress("[%d]" % i, address + i * elem.GetByteSize(), elem)


def length_of(sequence):
    address, length, _elem = sequence_parts(sequence)
    return None if address is None else length


def c_text(value, address, limit=64):
    error = lldb.SBError()
    text = value.GetProcess().ReadCStringFromMemory(address, limit, error)
    return text if error.Success() else None


def cell_member(cell, name):
    """A field of the struct a raw.Cell points to, or None."""
    inner = cell_value(cell)
    return None if inner is None else inner.GetChildMemberWithName(name)


def lock_state(value):
    """'locked by NAME', 'unlocked', or None when the build doesn't record owners."""
    frame = value.GetFrame()
    if frame.IsValid() and frame.GetFunction().GetIsOptimized():
        return None  # release builds always store 0
    owner = cell_member(member(value, "_state"), "owner")
    if owner is None:
        return None
    address = owner.GetValueAsUnsigned(0)
    if address == 0:
        return "unlocked"
    # The owner is the address of the owning thread's name pointer.
    error = lldb.SBError()
    name_ptr = value.GetProcess().ReadPointerFromMemory(address, error)
    name = c_text(value, name_ptr) if error.Success() and name_ptr else None
    return "locked by %s" % (name or "a thread")


def once_value(cell):
    """The value of a OnceCell, or None when it has none."""
    slot = cell_member(member(cell, "_slot"), "value?")
    return None if slot is None else optional_payload(slot)


def channel_state(value):
    chan = member(value, "_chan")
    if not chan.GetValueAsUnsigned(0):
        return None, None
    chan = chan.Dereference()
    return chan, cell_value(chan.GetChildMemberWithName("state"))


def channel_items(state):
    """The queued values, oldest first: `front` reversed, then `back`."""
    front, back = state.GetChildMemberWithName("front"), state.GetChildMemberWithName("back")
    n_front, n_back = length_of(front) or 0, length_of(back) or 0
    out = []
    for i in range(min(n_front, MAX_ITEMS)):
        out.append(item(front, n_front - 1 - i))
    for i in range(min(n_back, MAX_ITEMS - len(out))):
        out.append(item(back, i))
    return [it.GetChildMemberWithName("value") for it in out if it is not None]


def deque_items(value):
    data, cap = member(value, "_data"), unsigned(raw(value), "_cap")
    head, length = unsigned(raw(value), "_head"), unsigned(raw(value), "_len")
    elem = data.GetType().GetPointeeType()
    if not elem.IsValid():
        elem = data.GetType().GetCanonicalType().GetPointeeType()
    address = data.GetValueAsUnsigned(0)
    if length > cap or (length and not readable(value, address, cap, elem.GetByteSize())):
        return None
    size = elem.GetByteSize()
    return [value.CreateValueFromAddress("[%d]" % i, address + ((head + i) % cap) * size, elem)
            for i in range(min(length, MAX_ITEMS))]


def bitset_members(value, limit=50):
    words = member(value, "_words")
    out = []
    for w in range(min(length_of(words) or 0, MAX_ITEMS)):
        bits = item(words, w).GetValueAsUnsigned(0)
        for b in range(64):
            if bits >> b & 1:
                out.append(w * 64 + b)
                if len(out) >= limit:
                    return out
    return out


def btree_entries(value):
    """The keys and values of a BTreeMap in key order, or None for a damaged tree."""
    nodes = member(value, "_nodes")
    if not unsigned(raw(value), "_len"):
        return []
    out = []

    def walk(index, depth):
        node = item(nodes, index)
        if node is None or depth > MAX_DEPTH or len(out) >= MAX_ITEMS:
            return False
        keys, vals, kids = (node.GetChildMemberWithName(n) for n in ("keys", "vals", "kids"))
        n_keys, n_kids = length_of(keys) or 0, length_of(kids) or 0
        for i in range(n_keys):
            if n_kids and not walk(item(kids, i).GetValueAsSigned(-1), depth + 1):
                return False
            out.append((item(keys, i), item(vals, i)))
        return not n_kids or walk(item(kids, n_keys).GetValueAsSigned(-1), depth + 1)

    return out if walk(unsigned(raw(value), "_root"), 0) else None


def plural(n, word):
    return "%d %s%s" % (n, word, "" if n == 1 else "s")


@summary
def std_summary(value):
    kind = std_kind(value.GetType())
    if kind == "atomic":
        inner = cell_value(member(value, "_cell"))
        return describe(inner) if inner is not None else "<invalid atomic>"
    if kind == "lock":
        inner, state = cell_member(member(value, "_state"), "value"), lock_state(value)
        text = describe(inner) if inner is not None else "<invalid lock>"
        return text if state is None else "%s: %s" % (state, text)
    if kind in ("once_cell", "lazy"):
        cell = value if kind == "once_cell" else member(value, "_cell")
        inner = once_value(cell)
        if inner is None:
            return "empty" if kind == "once_cell" else "not computed yet"
        return describe(inner)
    if kind in ("sender", "receiver"):
        chan, state = channel_state(value)
        if state is None:
            return "<invalid channel>"
        queued = (length_of(state.GetChildMemberWithName("front")) or 0) + (length_of(state.GetChildMemberWithName("back")) or 0)
        capacity = chan.GetChildMemberWithName("capacity").GetValueAsSigned(-1)
        text = "%d of %d queued" % (queued, capacity) if capacity > 0 else "%d queued" % queued
        other = "receivers" if kind == "sender" else "senders"
        if state.GetChildMemberWithName(other).GetValueAsSigned(0) == 0:
            text += ", closed"
        return text
    if kind == "arena":
        state = cell_value(member(value, "_state"))
        if state is None:
            return "<invalid arena>"
        start, next_free = unsigned(state, "start"), unsigned(state, "next")
        used = unsigned(state, "done") + (next_free - start if start and next_free >= start else 0)
        return "%s in %s" % (plural(used, "byte"), plural(length_of(member(state, "chunks")) or 0, "chunk"))
    if kind in ("deque", "queue"):
        items = deque_items(value if kind == "deque" else member(value, "_items"))
        return "<invalid deque>" if items is None else "len %d" % len(items)
    if kind == "priority_queue":
        heap = member(value, "_heap")
        n = length_of(heap)
        if n is None:
            return "<invalid priority queue>"
        return "len %d, next %s" % (n, describe(item(heap, 0))) if n else "len 0"
    if kind == "bitset":
        members = bitset_members(value)
        count = unsigned(raw(value), "_count")
        more = ", …" if count > len(members) else ""
        return "len %d {%s%s}" % (count, ", ".join(map(str, members)), more)
    if kind == "btree_map":
        entries = btree_entries(value)
        return "<invalid tree>" if entries is None else "len %d" % unsigned(raw(value), "_len")
    if kind == "interner":
        return "len %d" % (length_of(member(value, "_names")) or 0)
    return ""


class StdChildren(Children):
    def update(self):
        kind = std_kind(self.value.GetType())
        self.items = []
        if kind == "lock":
            inner = cell_member(member(self.value, "_state"), "value")
            self.items = self.forward(inner)
        elif kind in ("once_cell", "lazy"):
            cell = self.value if kind == "once_cell" else member(self.value, "_cell")
            self.items = self.forward(once_value(cell))
        elif kind in ("sender", "receiver"):
            _chan, state = channel_state(self.value)
            if state is not None:
                self.items = [v.Clone("[%d]" % i) for i, v in enumerate(channel_items(state))]
        elif kind in ("deque", "queue"):
            self.items = deque_items(self.value if kind == "deque" else member(self.value, "_items")) or []
        elif kind == "priority_queue":
            heap = member(self.value, "_heap")
            self.items = [item(heap, i) for i in range(min(length_of(heap) or 0, MAX_ITEMS))]
        elif kind == "btree_map":
            self.items = [v.Clone("[%s]" % describe(k)) for k, v in btree_entries(self.value) or []]
        elif kind == "interner":
            names = member(self.value, "_names")
            self.items = [item(names, i) for i in range(min(length_of(names) or 0, MAX_ITEMS))]
        elif kind is None and not is_moved(self.value):
            # lldb picks formatters by type name, so a program's own type with a std name can land here.
            fields = raw(self.value)
            self.items = [fields.GetChildAtIndex(i) for i in range(fields.GetNumChildren())]
        self.items = [v for v in self.items if v is not None]
        self.count = len(self.items)
        return False

    def forward(self, inner):
        if inner is None or inner.GetType().GetName() == "string":  # a string shows as its text
            return []
        inner = shown(inner)
        return [inner.GetChildAtIndex(i) for i in range(min(inner.GetNumChildren(), MAX_ITEMS))]

    def has_children(self):
        return self.count > 0

    def get_child_at_index(self, i):
        return self.items[i] if 0 <= i < self.count else None


# Expressions: a read-only part of Lowlight, evaluated in a stopped frame.

MAX_EVAL_TEXT = 1 << 20  # bytes of a string read for an expression


class EvalError(Exception):
    pass


def unsupported(what):
    return EvalError("not supported in the debugger: %s" % what)


class Val:
    """A value: kind is int, float, bool, char, string, none, enum or value (an lldb value).
    Integers carry their width in bits and whether they are signed; a literal has no width."""

    def __init__(self, kind, data, bits=None, signed=True, type_name="", path=None):
        self.kind, self.data, self.bits, self.signed = kind, data, bits, signed
        self.type_name, self.path = type_name, path


TOKEN = re.compile(
    r"\s*(?:(?P<float>\d[\d_]*\.\d[\d_]*(?:[eE][+-]?\d+)?)|(?P<int>0[xX][0-9a-fA-F_]+|0[bB][01_]+|\d[\d_]*)"
    r"|(?P<str>\"(?:[^\"\\]|\\.)*\")|(?P<char>'(?:[^'\\]|\\.)+')"
    r"|(?P<name>[A-Za-z_]\w*[?!]?)|(?P<op>\?\?|==|!=|<=|>=|\?\.|[-+*/%<>()\[\].,]))"
)
ESCAPES = {"n": "\n", "t": "\t", "r": "\r", "0": "\0", "\\": "\\", '"': '"', "'": "'", "$": "$"}


def unescape(text):
    out, i = [], 0
    while i < len(text):
        ch = text[i]
        if ch == "\\" and i + 1 < len(text):
            i += 1
            ch = ESCAPES.get(text[i])
            if ch is None:
                raise unsupported("the escape \\%s" % text[i])
        out.append(ch)
        i += 1
    return "".join(out)


def tokenize(text):
    tokens, pos = [], 0
    text = text.rstrip()
    while pos < len(text):
        m = TOKEN.match(text, pos)
        if not m or m.end() == pos:
            raise EvalError("unexpected %r" % text[pos:].strip()[:10])
        kind = m.lastgroup
        tokens.append((kind, m.group(kind)))
        pos = m.end()
    tokens.append(("end", ""))
    return tokens


class Evaluator:
    def __init__(self, frame, text):
        self.frame, self.tokens, self.i = frame, tokenize(text), 0

    def peek(self, offset=0):
        return self.tokens[min(self.i + offset, len(self.tokens) - 1)]

    def take(self):
        tok = self.tokens[self.i]
        self.i += 1
        return tok

    def accept(self, op):
        if self.peek() in (("op", op), ("name", op)):
            self.i += 1
            return True
        return False

    def expect(self, op):
        if not self.accept(op):
            raise EvalError("expected %s" % op)

    def run(self):
        value = self.coalesce()
        if self.peek()[0] != "end":
            raise EvalError("unexpected %r" % self.peek()[1])
        return value

    # Loosest first, as in the specification's precedence table.

    def coalesce(self):
        left = self.disjunction()
        if self.accept("??"):
            right = self.coalesce()
            if left.kind == "none":
                return right
            return left
        return left

    def disjunction(self):
        left = self.conjunction()
        while self.accept("or"):
            if truth(left):
                self.skip(self.conjunction)
                left = Val("bool", True)
            else:
                left = Val("bool", truth(self.conjunction()))
        return left

    def conjunction(self):
        left = self.equality()
        while self.accept("and"):
            if not truth(left):
                self.skip(self.equality)
                left = Val("bool", False)
            else:
                left = Val("bool", truth(self.equality()))
        return left

    def skip(self, parse):
        """Parses an operand that is not evaluated."""
        frame, self.frame = self.frame, None
        try:
            parse()
        except EvalError:
            pass
        finally:
            self.frame = frame

    def equality(self):
        left = self.comparison()
        for op in ("==", "!="):
            if self.accept(op):
                equal = values_equal(left, self.comparison())
                return Val("bool", equal == (op == "=="))
        return left

    def comparison(self):
        left = self.additive()
        for op in ("<=", ">=", "<", ">"):
            if self.accept(op):
                right = self.additive()
                a, b = ordered(left, right)
                return Val("bool", {"<": a < b, "<=": a <= b, ">": a > b, ">=": a >= b}[op])
        return left

    def additive(self):
        left = self.multiplicative()
        while self.peek() in (("op", "+"), ("op", "-")):
            op = self.take()[1]
            left = arithmetic(op, left, self.multiplicative())
        return left

    def multiplicative(self):
        left = self.prefix()
        while self.peek() in (("op", "*"), ("op", "/"), ("op", "%")):
            op = self.take()[1]
            left = arithmetic(op, left, self.prefix())
        return left

    def prefix(self):
        if self.accept("-"):
            value = self.prefix()
            if value.kind == "float":
                return Val("float", -value.data)
            return arithmetic("-", Val("int", 0, value.bits, value.signed), value)
        if self.accept("*"):
            value = self.prefix()
            target = referred_to(value)
            if target is None:
                if value.kind == "none":
                    return value
                raise EvalError("`*` needs a reference, not %s" % kind_name(value))
            return target
        if self.accept("not"):
            value = self.prefix()
            if value.kind != "bool":
                raise EvalError("`not` needs a bool, not %s" % kind_name(value))
            return Val("bool", not value.data)
        return self.postfix()

    def postfix(self):
        value = self.primary()
        while True:
            if self.accept(".") or self.accept("?."):
                kind, name = self.take()
                if kind == "int":
                    value = field(value, int(name), self.frame)
                elif kind == "name":
                    if self.accept("("):
                        self.expect(")")
                        value = method(value, name)
                    else:
                        value = field(value, name, self.frame)
                else:
                    raise EvalError("expected a field name after `.`")
            elif self.accept("["):
                key = self.coalesce()
                self.expect("]")
                value = index(value, key, self.frame)
            elif self.peek() == ("op", "("):
                raise unsupported("calling functions")
            else:
                return value

    def primary(self):
        kind, text = self.take()
        if kind == "int":
            return Val("int", int(text.replace("_", ""), 0))
        if kind == "float":
            return Val("float", float(text.replace("_", "")))
        if kind == "str":
            if "$" in text.replace("\\$", ""):
                raise unsupported("string interpolation")
            return Val("string", unescape(text[1:-1]))
        if kind == "char":
            ch = unescape(text[1:-1])
            if len(ch) != 1:
                raise EvalError("a char holds one character")
            return Val("char", ch)
        if kind == "op" and text == "(":
            value = self.coalesce()
            self.expect(")")
            return value
        if kind == "name":
            if text in ("true", "false"):
                return Val("bool", text == "true")
            if text == "none":
                return Val("none", None)
            return self.variable(text)
        raise EvalError("unexpected %r" % text if text else "the expression ends too early")

    def variable(self, name):
        if self.peek() == ("op", "("):
            raise unsupported("calling functions")
        if self.frame is None:  # an operand that is skipped
            return Val("none", None)
        candidates = [name]
        if name[-1] in "?!":
            candidates.append(name[:-1])
        else:
            candidates += [name + "?", name + "!"]
        for candidate in candidates:
            found = self.frame.FindVariable(candidate)
            if found.IsValid():
                return from_lldb(found, name, name if re.match(r"^\w+$", candidate) else None)
        # A top-level value.
        for candidate in candidates:
            found = self.frame.FindValue(candidate, lldb.eValueTypeVariableGlobal)
            if not found.IsValid():
                found = self.frame.FindValue(candidate, lldb.eValueTypeVariableStatic)
            if not found.IsValid():
                found = self.frame.GetThread().GetProcess().GetTarget().FindFirstGlobalVariable(candidate)
            if found.IsValid():
                return from_lldb(found, name, name if re.match(r"^\w+$", candidate) else None)
        # `Color.red`: a variant of an enum.
        if self.peek() == ("op", ".") and self.peek(1)[0] == "name" and self.peek(2) != ("op", "("):
            self.take()
            return Val("enum", self.take()[1], type_name=name)
        raise EvalError("no variable named %s here" % name)


def kind_name(value):
    if value.kind == "int" and value.bits:
        return "%s%d" % ("i" if value.signed else "u", value.bits)
    if value.kind == "value":
        return value.type_name or "a value"
    return value.kind


def truth(value):
    if value.kind != "bool":
        raise EvalError("`and` and `or` need bools, not %s" % kind_name(value))
    return value.data


def wrap(number, bits, signed):
    bits = bits or 64
    number &= (1 << bits) - 1
    if signed and number >= 1 << (bits - 1):
        number -= 1 << bits
    return number


def integer_type(a, b):
    """The width and signedness of an operation on a and b: a literal adapts to the other side."""
    if a.bits and b.bits and (a.bits, a.signed) != (b.bits, b.signed):
        raise EvalError("mismatched types %s and %s" % (kind_name(a), kind_name(b)))
    if a.bits:
        return a.bits, a.signed
    return b.bits, b.signed if b.bits else True


def arithmetic(op, a, b):
    if a.kind == "float" and b.kind == "float":
        x, y = a.data, b.data
        if op == "%":
            import math

            return Val("float", math.fmod(x, y) if y != 0 else float("nan"))
        if op == "/":
            if y == 0:
                return Val("float", float("nan") if x == 0 or x != x else float("inf") * (1 if x > 0 else -1))
            return Val("float", x / y)
        return Val("float", {"+": x + y, "-": x - y, "*": x * y}[op])
    if a.kind != "int" or b.kind != "int":
        raise EvalError("`%s` needs two numbers of the same type, not %s and %s" % (op, kind_name(a), kind_name(b)))
    bits, signed = integer_type(a, b)
    x, y = a.data, b.data
    if op in "/%":
        if y == 0:
            raise EvalError("division by zero")
        q = abs(x) // abs(y) * (1 if (x < 0) == (y < 0) else -1)  # toward zero
        result = q if op == "/" else x - q * y
    else:
        result = {"+": x + y, "-": x - y, "*": x * y}[op]
    return Val("int", wrap(result, bits, signed), bits, signed)


def ordered(a, b):
    if a.kind == b.kind == "int":
        integer_type(a, b)
        return a.data, b.data
    if a.kind == b.kind and a.kind in ("float", "char", "string"):
        return a.data, b.data
    raise EvalError("can't order %s and %s" % (kind_name(a), kind_name(b)))


def values_equal(a, b):
    if a.kind == "enum" and b.kind == "enum":
        types = [t.split(".")[-1].split("[")[0] for t in (a.type_name, b.type_name)]
        if all(types) and types[0] != types[1]:
            raise EvalError("mismatched types %s and %s" % (a.type_name, b.type_name))
        return a.data == b.data
    if a.kind == "none" or b.kind == "none":
        return a.kind == b.kind
    if a.kind == b.kind == "value" and a.type_name == b.type_name:
        targets = ref_target(a.data), ref_target(b.data)
        if None not in targets:  # references are equal if they refer to the same value
            return targets[0].GetLoadAddress() == targets[1].GetLoadAddress()
    if a.kind == "int" and b.kind == "int":
        integer_type(a, b)
    elif a.kind != b.kind or a.kind == "value":
        raise EvalError("can't compare %s and %s" % (kind_name(a), kind_name(b)))
    return a.data == b.data


def read_full_string(value):
    value = raw(value)
    data, length = unsigned(value, "data"), unsigned(value, "len")
    if length == 0:
        return ""
    if length > MAX_EVAL_TEXT:
        raise EvalError("the string is too long to read (%d bytes)" % length)
    error = lldb.SBError()
    content = value.GetProcess().ReadMemory(data, length, error)
    if not error.Success() or content is None:
        raise EvalError("can't read the string at 0x%x" % data)
    return content.decode("utf-8", "replace")


def from_lldb(value, name, path):
    """A Val for an lldb value. name describes it in messages."""
    if not value.IsValid() or value.GetError().Fail():
        raise EvalError("can't read %s" % name)
    if is_moved(value):
        raise EvalError("%s was moved" % name)
    sbtype = value.GetType()
    type_name = sbtype.GetName() or ""
    canonical = sbtype.GetCanonicalType()
    basic = canonical.GetBasicType()
    if type_name == "string":
        return Val("string", read_full_string(value), type_name=type_name, path=path)
    if type_name == "char" and sbtype.GetByteSize() == 4:
        code = value.GetValueAsUnsigned(0)
        if code > 0x10FFFF:
            raise EvalError("%s holds an invalid char" % name)
        return Val("char", chr(code), type_name=type_name, path=path)
    if basic == lldb.eBasicTypeBool:
        return Val("bool", value.GetValueAsUnsigned(0) != 0, path=path)
    if basic in (lldb.eBasicTypeFloat, lldb.eBasicTypeDouble):
        return Val("float", float(value.GetValue()), path=path)
    if canonical.GetTypeClass() == lldb.eTypeClassEnumeration:
        return Val("enum", value.GetValue() or "", type_name=type_name, path=path)
    if canonical.GetTypeClass() == lldb.eTypeClassBuiltin and canonical.GetTypeFlags() & lldb.eTypeIsInteger:
        # lldb gives i8 C's char, which is unsigned on ARM Linux; u8 is always unsigned char.
        signed = bool(canonical.GetTypeFlags() & lldb.eTypeIsSigned) or canonical.GetName() == "char"
        bits = sbtype.GetByteSize() * 8
        number = wrap(value.GetValueAsSigned(0), bits, True) if signed else value.GetValueAsUnsigned(0)
        return Val("int", number, bits, signed, type_name, path)
    if type_name.startswith("?"):
        payload = optional_payload(value)
        if payload is None:
            return Val("none", None, type_name=type_name)
        return from_lldb(payload, name, None)
    if is_tagged(canonical, None):
        tag, payload = tagged_parts(value)
        return Val("enum", tag.GetValue() or "", type_name=type_name, path=path) if payload is None else Val(
            "value", value, type_name=type_name, path=path
        )
    return Val("value", value, type_name=type_name, path=path)


def is_sequence(value):
    name = value.type_name
    return name.startswith("[") or name.startswith("SliceRef[")


def is_table(value):
    return re.match(r"^(#|Map|Set)\[", value.type_name) is not None


def referred_to(value):
    """What a reference refers to, which may be another reference, or None if value isn't one."""
    target = ref_target(value.data) if value.kind == "value" else None
    return None if target is None else from_lldb(target, value.type_name, value.path)


def followed(value):
    """The value at the end of a chain of references; any other value as it is."""
    while (target := referred_to(value)) is not None:
        value = target
    return value


def field(value, name, frame):
    value = followed(value)
    if value.kind == "none":
        return value  # `a?.b` on none
    if value.kind != "value":
        raise EvalError("%s has no field %s" % (kind_name(value), name))
    target = raw(value.data)
    if is_interface(target.GetType().GetCanonicalType(), None):
        target = interface_target(target) or target
    if isinstance(name, int):
        if not (value.type_name.startswith("+[") or target.GetType().GetName().startswith("+[")):
            raise EvalError("%s is not a tuple" % value.type_name)
        child = target.GetChildAtIndex(name)
        label = str(name)
    else:
        child = target.GetChildMemberWithName(name)
        if not child.IsValid():
            child = target.GetChildMemberWithName(name + "?")
        label = name
    if not child.IsValid():
        raise EvalError("%s has no field %s" % (value.type_name, name))
    path = value.path + "." + label if value.path and isinstance(name, str) else None
    return from_lldb(child, label, path)


def sequence_length(value):
    address, length, _elem = sequence_parts(value.data)
    if address is None:
        raise EvalError("the list looks invalid (len %d)" % length)
    return length


def index(value, key, frame):
    value = followed(value)
    if value.kind == "string":
        raise unsupported("indexing strings")
    if value.kind != "value":
        raise EvalError("can't index %s" % kind_name(value))
    if is_sequence(value):
        if key.kind != "int":
            raise EvalError("a list index is an int, not %s" % kind_name(key))
        address, length, elem = sequence_parts(value.data)
        if address is None:
            raise EvalError("the list looks invalid (len %d)" % length)
        if not 0 <= key.data < length:
            raise EvalError("index %d out of bounds for length %d" % (key.data, length))
        item = value.data.CreateValueFromAddress("[%d]" % key.data, address + key.data * elem.GetByteSize(), elem)
        path = "%s[%d]" % (value.path, key.data) if value.path else None
        return from_lldb(item, "[%d]" % key.data, path)
    if is_table(value):
        entries, used, _count, entry = table_parts(value.data)
        if entries is None:
            raise EvalError("the map looks invalid")
        for i in range(used):
            slot = value.data.CreateValueFromAddress("entry", entries + i * entry.GetByteSize(), entry)
            if not slot.GetChildMemberWithName("alive").GetValueAsUnsigned(0):
                continue
            if values_equal(from_lldb(slot.GetChildMemberWithName("key"), "key", None), key):
                val = slot.GetChildMemberWithName("val")
                if not val.IsValid():
                    raise unsupported("indexing sets")
                return from_lldb(val, "value", None)
        raise EvalError("no key %s in the map" % display(key))
    raise EvalError("can't index %s" % value.type_name)


def method(value, name):
    value = followed(value)
    if name not in ("len", "is_empty"):
        raise unsupported("calling .%s()" % name)
    if value.kind == "string":
        length = len(value.data.encode("utf-8"))
    elif value.kind == "value" and is_sequence(value):
        length = sequence_length(value)
    elif value.kind == "value" and is_table(value):
        entries, _used, count, _entry = table_parts(value.data)
        if entries is None:
            raise EvalError("the map looks invalid")
        length = count
    else:
        raise EvalError("%s has no .%s()" % (kind_name(value), name))
    return Val("bool", length == 0) if name == "is_empty" else Val("int", length, 64, True)


def display(value):
    if value.kind == "int":
        return str(value.data)
    if value.kind == "float":
        text = repr(value.data)
        return {"inf": "inf", "-inf": "-inf", "nan": "nan"}.get(text, text)
    if value.kind == "bool":
        return "true" if value.data else "false"
    if value.kind == "char":
        return "'%s'" % ("\\'" if value.data == "'" else quote(value.data)[1:-1])
    if value.kind == "string":
        return quote(value.data)
    if value.kind in ("none", "enum"):
        return value.data or "none"
    return describe(value.data)


def evaluate(frame, text):
    """Evaluates text in frame. The result is a dict with `result` and `type`, `path` (a variable
    path lldb can expand) when the value has parts, or `error`."""
    try:
        value = Evaluator(frame, text).run()
    except EvalError as e:
        return {"error": str(e)}
    out = {"result": display(value), "type": value.type_name or kind_name(value)}
    if value.kind == "value" and value.path:
        out["path"] = value.path
    return out


def interpolate(frame, text):
    """text with Lowlight's `$name` and `${expr}` filled in from frame; errors show inline."""
    out, i = [], 0
    while i < len(text):
        ch = text[i]
        if ch == "\\" and text[i + 1 : i + 2] == "$":
            out.append("$")
            i += 2
            continue
        if ch != "$":
            out.append(ch)
            i += 1
            continue
        if text[i + 1 : i + 2] == "{":
            depth, j = 1, i + 2
            while j < len(text) and depth:
                depth += {"{": 1, "}": -1}.get(text[j], 0)
                j += 1
            expr, i = text[i + 2 : j - 1], j
        else:
            m = re.match(r"[A-Za-z_]\w*[?!]?", text[i + 1 :])
            if not m:
                out.append("$")
                i += 1
                continue
            expr, i = m.group(0), i + 1 + m.end()
        try:
            value = Evaluator(frame, expr).run()
            out.append(value.data if value.kind in ("string", "char") else display(value))
        except EvalError as e:
            out.append("<%s: %s>" % (expr, e))
    return "".join(out)


# Conditions and log messages of breakpoints, by breakpoint ID, set by the debug adapter.
breakpoint_options = {}


def breakpoint_hit(frame, bp_loc, _internal_dict):
    """Decides whether a breakpoint with a Lowlight condition or log message stops."""
    condition, log = breakpoint_options.get(bp_loc.GetBreakpoint().GetID(), (None, None))
    if condition:
        try:
            value = Evaluator(frame, condition).run()
            if value.kind != "bool":
                raise EvalError("the condition is %s, not a bool" % kind_name(value))
        except EvalError as e:
            print("lowlight-log:breakpoint condition `%s`: %s" % (condition, e))
            return True
        if not value.data:
            return False
    if log is not None:
        for line in interpolate(frame, log).split("\n"):
            print("lowlight-log:" + line)
        return False
    return True


def set_breakpoint_options(options):
    """options: [breakpoint ID, condition or None, log message or None] for each breakpoint."""
    target = lldb.debugger.GetSelectedTarget()
    for bp_id, condition, log in options:
        breakpoint = target.FindBreakpointByID(bp_id)
        if not breakpoint.IsValid():
            continue
        if condition or log is not None:
            breakpoint_options[bp_id] = (condition, log)
            breakpoint.SetScriptCallbackFunction(NAME + ".breakpoint_hit")
        elif breakpoint_options.pop(bp_id, None) is not None:
            breakpoint.SetCommandLineCommands(lldb.SBStringList())
            lldb.debugger.HandleCommand("breakpoint command delete %d" % bp_id)


def enum_value(type_name, variant):
    """Prints the number of a variant of a plain enum after the marker, nothing if there is no such
    variant, or "none" if the type is an enum with payloads."""
    sbtype = lldb.debugger.GetSelectedTarget().FindFirstType(type_name).GetCanonicalType()
    if sbtype.GetTypeClass() == lldb.eTypeClassStruct:
        print("lowlight-stop:none")
        return
    members = sbtype.GetEnumMembers()
    for i in range(members.GetSize()):
        member = members.GetTypeEnumMemberAtIndex(i)
        if member.GetName() == variant:
            print("lowlight-stop:%d" % member.GetValueAsSigned())
            return
    print("lowlight-stop:")


def dap_evaluate(thread_id, frame_index, text):
    """evaluate for the debug adapter, which names a frame by thread ID and index (thread 0: the
    selected one). Prints the answer as JSON after the stop marker."""
    import json

    process = lldb.debugger.GetSelectedTarget().GetProcess()
    thread = process.GetThreadByID(thread_id) if thread_id else process.GetSelectedThread()
    frame = thread.GetFrameAtIndex(frame_index)
    if not frame.IsValid():
        answer = {"error": "the program is not stopped"}
    else:
        answer = evaluate(frame, text)
    print("lowlight-stop:" + json.dumps(answer))


def frame_sources(thread_id, indexes):
    """Prints where the given frames of a thread are in the source, as a JSON list after the stop
    marker, with null for a frame without a line."""
    import json

    thread = lldb.debugger.GetSelectedTarget().GetProcess().GetThreadByID(thread_id)
    sources = []
    for i in indexes:
        line = thread.GetFrameAtIndex(i).GetLineEntry()
        if line.IsValid() and line.GetLine() != 0:
            sources.append({"path": line.GetFileSpec().fullpath, "line": line.GetLine(), "column": line.GetColumn()})
        else:
            sources.append(None)
    print("lowlight-stop:" + json.dumps(sources))


# Stops.


def is_user_frame(frame):
    """Whether frame runs code of the program itself, not of std or the runtime."""
    line = frame.GetLineEntry()
    if not line.IsValid() or line.GetLine() == 0:
        return False
    return (line.GetFileSpec().GetFilename() or "").endswith(".ll") and not (
        frame.GetFunctionName() or ""
    ).startswith("std.")


def panic_message(frame):
    """The message of the panic that stopped the program in frame, or None."""
    if frame.GetSymbol().GetName() != "ll_debug_panic":
        return None
    error = lldb.SBError()
    address = frame.FindRegister("arg1").GetValueAsUnsigned(0)
    text = frame.GetThread().GetProcess().ReadCStringFromMemory(address, 4096, error)
    return text if error.Success() else "panic"


def stack_overflowed(frame):
    """Whether the memory access that stopped the program in frame was past the end of its stack."""
    address = re.search(r"address[=:] *(0x[0-9a-f]+)", frame.GetThread().GetStopDescription(256) or "")
    return address is not None and abs(int(address.group(1), 16) - frame.GetSP()) < 1 << 16


def stop_message(thread):
    """Why thread stopped, for a panic or a stack overflow; otherwise None."""
    frame = thread.GetFrameAtIndex(0)
    message = panic_message(frame)
    if message is None and thread.GetStopReason() in (lldb.eStopReasonException, lldb.eStopReasonSignal) and stack_overflowed(frame):
        message = "stack overflow"
    return message


class StopHook:
    """Shows the program's own code when it panics or crashes."""

    def __init__(self, target, _args, _dict):
        self.target = target

    def handle_stop(self, context, stream):
        thread = context.GetThread()
        frame = thread.GetFrameAtIndex(0)
        reason = thread.GetStopReason()
        if reason == lldb.eStopReasonBreakpoint and frame.GetSymbol().GetName() == "main" and not frame.GetFunction().IsValid():
            # `b main` also matches the C entry point, which calls the program's main.
            return False
        message = panic_message(frame)
        if message is not None:
            stream.Print("panic: %s\n" % message)
        elif reason not in (lldb.eStopReasonException, lldb.eStopReasonSignal):
            return True
        elif stack_overflowed(frame):
            stream.Print("panic: stack overflow\n")
        for frame in thread:
            if is_user_frame(frame):
                thread.SetSelectedFrame(frame.GetFrameID())
                break
        return True


class WrapperRecognizer:
    """Hides the frames of the functions the compiler generates to pass a call on, as for a method of
    an interface. lldb steps out of a function to the next frame that isn't hidden. lldb 21 would
    otherwise not stop: it steps through the wrapper, which has no lines, and then runs on. Older
    versions stop and don't ask should_hide."""

    def get_recognized_arguments(self, _frame):
        return []

    def should_hide(self, frame):
        # A function of the program's own can have the same name, but its calls have lines.
        return frame.GetLineEntry().GetLine() == 0


def inlined_name(frame, _dict, with_args=True):
    """What lldb leaves out of an inlined frame's name when the frame stops in a nested block: lldb
    only names the inlined function when the innermost block is the inlined one itself."""
    if not frame.IsInlined() or frame.GetBlock().IsInlined():
        return ""
    name = frame.GetDisplayFunctionName() or "?"
    if not with_args:
        return " [inlined] " + name
    args = []
    for v in frame.GetVariables(True, False, False, True):
        text = None if v.GetError().Fail() else (v.GetSummary() or v.GetValue())
        args.append("%s=%s" % (v.GetName(), text or "<unavailable>"))
    return " [inlined] %s(%s)" % (name, ", ".join(args))


def inlined_name_only(frame, _dict):
    return inlined_name(frame, _dict, False)


def name_inlined_frames(debugger):
    """Adds inlined_name after the function name in lldb's frame formats."""
    instance = debugger.GetInstanceName()
    for setting, field, function in (("frame-format", "${function.name-with-args}", "inlined_name"),
                                     ("frame-format-unique", "${function.name-without-args}", "inlined_name_only")):
        current = debugger.GetInternalVariableValue(setting, instance)
        text = "".join(current.GetStringAtIndex(i) for i in range(current.GetSize()))
        hook = "${script.frame:%s.%s}" % (NAME, function)
        if field in text and hook not in text:
            debugger.SetInternalVariable(setting, text.replace(field, field + hook, 1), instance)


def __lldb_init_module(debugger, _dict):
    interpreter = debugger.GetCommandInterpreter()

    def run(command):
        # An lldb too old for an option shows those values unformatted.
        interpreter.HandleCommand(command, lldb.SBCommandReturnObject())

    def formatter(match, summary, children=None, options="-v"):
        run("type summary add -w lowlight %s -F %s.%s %s" % (options, NAME, summary, match))
        if children:
            run("type synthetic add -w lowlight -l %s.%s %s" % (NAME, children, match))

    run("type format add -w lowlight -f d i8")
    run("type format add -w lowlight -f u u8")
    formatter("--recognizer-function %s.is_std" % NAME, "std_summary", "StdChildren", "-e")
    formatter("--recognizer-function %s.is_movable" % NAME, "movable_summary", "MovableChildren", "-e")
    formatter("string", "string_summary")
    formatter("char", "char_summary", options="")
    formatter("-x '^\\['", "sequence_summary", "SequenceChildren", "-e")
    formatter("-x '^SliceRef\\['", "sequence_summary", "SequenceChildren", "-e")
    formatter("-x '^(#|Map|Set)\\['", "table_summary", "TableChildren", "-e")
    formatter("-x '^\\?'", "optional_summary", "OptionalChildren")
    formatter("-x '^Ref\\['", "ref_summary", "RefChildren")
    formatter("-x '^(scoped )?(cl|fn|extern fn)\\('", "closure_summary")
    formatter("Error", "error_summary", None, "-e")
    formatter("ErrorFrame", "frame_summary")
    formatter("--recognizer-function %s.is_tagged" % NAME, "tagged_summary", "TaggedChildren")
    formatter("--recognizer-function %s.is_interface" % NAME, "interface_summary", "InterfaceChildren")
    run("type category enable lowlight")

    # -D is for targets created later.
    if debugger.GetSelectedTarget().IsValid():
        run("breakpoint set --name ll_debug_panic --breakpoint-name lowlight_panic")
    run("breakpoint set -D --name ll_debug_panic --breakpoint-name lowlight_panic")
    run("target stop-hook add -P %s.StopHook" % NAME)
    run("frame recognizer add -f false -l %s.WrapperRecognizer -x -s . -n ^wrapper$" % NAME)
    run("settings set target.process.thread.step-avoid-regexp ^std[.:]")
    name_inlined_frames(debugger)
