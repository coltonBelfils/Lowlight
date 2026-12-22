package types

import "testing"

func TestConcurrencyPropSuffixTypes(t *testing.T) {
	cl := &Func{Ret: TypeInt, Closure: true}
	send := cl.WithProps(PropSendable)
	if cl.Equals(send) || cl.Mangled() == send.Mangled() || !Rep(send).Equals(cl) {
		t.Fatalf("%s and %s must be different types with one representation", cl, send)
	}
	if !DropsProps(send, cl) || DropsProps(cl, send) {
		t.Fatal("properties convert away, never the reverse")
	}
	outer := &Func{Ret: send, Closure: true, Props: PropShareable}
	if got, want := outer.String(), "cl() (cl() int + Sendable) + Shareable"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	ifc := &Interface{Name: "Shape", CName: "ll_iface_Shape"}
	both := ifc.WithProps(PropSendable).WithProps(PropShareable)
	if both != ifc.WithProps(PropSendable|PropShareable) || both.BaseIface() != ifc || both.Equals(ifc) {
		t.Fatal("each property set of an interface is one type")
	}
	ifc.Methods = []InterfaceMethod{{Name: "area"}}
	ifc.SyncVariants()
	if len(both.Methods) != 1 || both.Props != PropSendable|PropShareable {
		t.Fatal("methods declared later must reach the property forms")
	}
}

// A failed condition must not leave behind the assumption that its type argument has the property.
func TestConcurrencyPropClaimsDoNotLeakAssumptions(t *testing.T) {
	bad := &Struct{Name: "Bad", Fields: []StructField{{Name: "p", Type: &Ptr{Elem: TypeInt}}}}
	claim := PropClaim{Prop: PropSendable, Cond: true, Needs: PropSendable}
	guard := &Struct{Name: "Guard", TypeArgs: []Type{bad}, Claims: []PropClaim{claim, claim}}
	guard.Fields = []StructField{{Name: "p", Type: &Ptr{Elem: bad}}}
	if HasProp(guard, PropSendable) {
		t.Fatal("Guard[Bad] must not be Sendable")
	}
}
