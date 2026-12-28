(* ===================================================================
   realtc test symbols — TwinCAT 3 reference declarations
   ===================================================================
   Source for the symbols the realtc suite (integration/realtc/)
   and cmd/plcclient expect on a live PLC. Three objects:

     1. ST_RealtcTest  — DUT (struct), for the REALTC_STRUCT test
     2. MAIN           — paste the VAR block into your MAIN program
     3. FB_RealtcRpc   — function block + NoOp method (RPC test)

   Create each object in your TwinCAT project (XAE), build it into
   the PLC project, and activate it. All symbols stay writable —
   the write tests toggle them; keep the PLC out of safety-relevant
   run mode while testing.

   Env-var mapping (see also the roadmap's realtc checklist):
     REALTC_SYMBOL            default MAIN.byByte
     REALTC_ARRAY             MAIN.arrDint   (DT 3 = DINT, len 4)
     REALTC_STRUCT            MAIN.stTest
     REALTC_STRUCT_FIELDS     Counter:3:4,Flag:33:1,Scale:4:4
     REALTC_RPC / _METHOD     MAIN.fbRpc / NoOp
                             (set REALTC_SYMBOL=MAIN.fbRpc for it)
   DT codes in REALTC_STRUCT_FIELDS are decimal ADS type codes:
   2=INT 3=DINT 4=REAL 5=LREAL 16=SINT 17=BYTE 18=WORD 19=DWORD
   20=LINT 21=LWORD 33=BOOL; the third part is the byte size.
   =================================================================== *)

(* --- 1. DUT: create a data type named ST_RealtcTest ---------------- *)
TYPE ST_RealtcTest :
STRUCT
    Counter : DINT;    (* field spec Counter:3:4  *)
    Flag    : BOOL;    (* field spec Flag:33:1    *)
    Scale   : REAL;    (* field spec Scale:4:4    *)
END_STRUCT
END_TYPE

(* --- 2. MAIN: paste this VAR block into your MAIN program ----------- *)
(* If MAIN already carries your logic, copy only the VAR..END_VAR
   section; the test suite never calls into the implementation. *)
(*
VAR
    byByte  : BYTE;             (* default symbol; size 1 — every
                                   base read/write test uses it *)
    byWord  : WORD;             (* manual unsigned-write checks *)
    rReal   : REAL;             (* manual float-write checks *)
    bBool   : BOOL;             (* manual bool-write checks *)
    arrDint : ARRAY[0..3] OF DINT;  (* REALTC_ARRAY=MAIN.arrDint *)
    stTest  : ST_RealtcTest;        (* REALTC_STRUCT=MAIN.stTest *)
    fbRpc   : FB_RealtcRpc;         (* RPC test instance (3 below) *)
END_VAR
*)

(* --- 3. FB_RealtcRpc: function block with one parameterless method -- *)
(* Create the FB, then add the method as its own POU child object.
   The RPC test calls InvokeRpc(MAIN.fbRpc, "NoOp", nil, nil) —
   no parameters, no return value. *)
(*
FUNCTION_BLOCK FB_RealtcRpc
VAR
    nCalls : DINT;    (* optional: count invocations *)
END_VAR
*)
(*
METHOD PUBLIC NoOp
nCalls := nCalls + 1;
END_METHOD
*)