package ingestion_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/ingestion"
	"github.com/kifiya/recon/internal/models"
)

func TestParseLedgerLoan267(t *testing.T) {
	csv := `_id,debitAccount,amount,creditAccount,referenceId,loanId,customerId,type,successful,createdAt,_class,failReason,loan_id
6750af3126fb0339ddeae324,0000004420101,840,1.0934520101e+10,193932c5a554A3CC82AA3D8,6750ac0462a9be3fb951fbbe,675086a7a6042c1c0e5769a9,PRINCIPAL,true,"December 4, 2024, 7:36 PM",ai.qena.cbs.model.database.Repayment,,267
6750af3226fb0339ddeae326,0000004420101,0,1.0934520101e+10,193932c5a554A3CC82AA3D8,6750ac0462a9be3fb951fbbe,675086a7a6042c1c0e5769a9,PENALTY,true,"December 4, 2024, 7:36 PM",ai.qena.cbs.model.database.Repayment,,267
6750af3226fb0339ddeae327,0000004420101,69,1.0934520101e+10,193932c5a554A3CC82AA3D8,6750ac0462a9be3fb951fbbe,675086a7a6042c1c0e5769a9,INTEREST,true,"December 4, 2024, 7:36 PM",ai.qena.cbs.model.database.Repayment,,267
6750af4426fb0339ddeae32b,0000004420101,"1,000",1.0934520101e+10,193932ca1f237E27323DF86,6750ac0462a9be3fb951fbbe,675086a7a6042c1c0e5769a9,PRINCIPAL,true,"December 4, 2024, 7:36 PM",ai.qena.cbs.model.database.Repayment,,267
6750af4426fb0339ddeae32d,0000004420101,0,1.0934520101e+10,193932ca1f237E27323DF86,6750ac0462a9be3fb951fbbe,675086a7a6042c1c0e5769a9,PENALTY,true,"December 4, 2024, 7:36 PM",ai.qena.cbs.model.database.Repayment,,267
6750af4426fb0339ddeae32e,0000004420101,0,1.0934520101e+10,193932ca1f237E27323DF86,6750ac0462a9be3fb951fbbe,675086a7a6042c1c0e5769a9,INTEREST,true,"December 4, 2024, 7:36 PM",ai.qena.cbs.model.database.Repayment,,267`

	result, err := ingestion.ParseLedger(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) > 0 {
		t.Fatalf("unexpected errors: %+v", result.Errors)
	}
	if len(result.Rows) != 2 {
		t.Fatalf("expected 2 grouped events, got %d", len(result.Rows))
	}

	totals := map[string]float64{}
	for _, row := range result.Rows {
		var ev models.LedgerRepaymentEvent
		if err := json.Unmarshal(row.NormalizedRow, &ev); err != nil {
			t.Fatal(err)
		}
		if ev.LoanID != "267" {
			t.Fatalf("expected loan 267, got %s", ev.LoanID)
		}
		totals[ev.ReferenceID] = ev.TotalAmount
	}
	if totals["193932c5a554A3CC82AA3D8"] != 909 {
		t.Fatalf("expected total 909, got %v", totals["193932c5a554A3CC82AA3D8"])
	}
	if totals["193932ca1f237E27323DF86"] != 1000 {
		t.Fatalf("expected total 1000, got %v", totals["193932ca1f237E27323DF86"])
	}
}

func TestParseLedgerSkipsUnsuccessful(t *testing.T) {
	csv := `_id,debitAccount,amount,creditAccount,referenceId,loanId,customerId,type,successful,createdAt,loan_id
abc,0000004420101,100,1.09e+10,ref1,internal,cust,PRINCIPAL,false,"December 4, 2024, 7:36 PM",267
def,0000004420101,50,1.09e+10,ref1,internal,cust,INTEREST,true,"December 4, 2024, 7:36 PM",267`

	result, err := ingestion.ParseLedger(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) > 0 {
		t.Fatalf("unexpected errors: %+v", result.Errors)
	}
	if len(result.Rows) != 1 {
		t.Fatalf("expected 1 event (failed principal skipped), got %d", len(result.Rows))
	}
	var ev models.LedgerRepaymentEvent
	if err := json.Unmarshal(result.Rows[0].NormalizedRow, &ev); err != nil {
		t.Fatal(err)
	}
	if ev.TotalAmount != 50 {
		t.Fatalf("expected total 50, got %v", ev.TotalAmount)
	}
}

func TestParseLedgerSampleFile(t *testing.T) {
	path := "../../../repayments_ledger.csv"
	f, err := os.Open(path)
	if err != nil {
		t.Skip("repayments_ledger.csv not available")
	}
	defer f.Close()

	result, err := ingestion.ParseLedger(uuid.New(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) > 0 {
		n := len(result.Errors)
		if n > 3 {
			n = 3
		}
		t.Fatalf("sample file errors: %+v", result.Errors[:n])
	}
	if len(result.Rows) < 28000 {
		t.Fatalf("expected ~28k grouped events, got %d", len(result.Rows))
	}
}
