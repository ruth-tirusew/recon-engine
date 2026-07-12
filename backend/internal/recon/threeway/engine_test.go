package threeway_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/ingestion"
	"github.com/kifiya/recon/internal/models"
	"github.com/kifiya/recon/internal/recon/threeway"
)

func TestThreeWayLoan267Matched(t *testing.T) {
	batchID := uuid.New()
	ledgerCSV := `_id,debitAccount,amount,creditAccount,referenceId,loanId,customerId,type,successful,createdAt,loan_id
6750af3126fb0339ddeae324,0000004420101,840,1.09e+10,193932c5a554A3CC82AA3D8,x,c,PRINCIPAL,true,"December 4, 2024, 7:36 PM",267
6750af3226fb0339ddeae327,0000004420101,69,1.09e+10,193932c5a554A3CC82AA3D8,x,c,INTEREST,true,"December 4, 2024, 7:36 PM",267
6750af3226fb0339ddeae326,0000004420101,0,1.09e+10,193932c5a554A3CC82AA3D8,x,c,PENALTY,true,"December 4, 2024, 7:36 PM",267`

	finCSV := `loan_id,client_id,transaction_id,amount,total_payable,transaction_date,loan_disbursement_date,gl_account_mapping
267,82,238,909,1909,"December 4, 2024","December 4, 2024",0000004420101`

	glCSV := `entry_id,reference_id,account_code,amount,posting_date
1,002ASPF243390003,0000004420101,909,2024-12-04`

	ledgerResult, _ := ingestion.ParseLedger(batchID, strings.NewReader(ledgerCSV))
	finResult, _ := ingestion.ParseFineract(batchID, strings.NewReader(finCSV))
	glResult, _ := ingestion.ParseGL(batchID, strings.NewReader(glCSV))

	engine := threeway.NewEngine(threeway.Config{DayDriftToleranceDays: 1})
	result, err := engine.Run(batchID, ledgerResult.Rows, glResult.Rows, finResult.Rows, time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Flags) != 0 {
		t.Fatalf("expected no flags for fully matched event, got %+v", result.Flags)
	}
}

func TestThreeWayMissingInLedger(t *testing.T) {
	batchID := uuid.New()
	finCSV := `loan_id,client_id,transaction_id,amount,total_payable,transaction_date,loan_disbursement_date,gl_account_mapping
267,82,238,909,1909,"December 4, 2024","December 4, 2024",0000004420101`
	glCSV := `entry_id,reference_id,account_code,amount,posting_date
1,002ASPF243390003,0000004420101,909,2024-12-04`

	finResult, _ := ingestion.ParseFineract(batchID, strings.NewReader(finCSV))
	glResult, _ := ingestion.ParseGL(batchID, strings.NewReader(glCSV))

	engine := threeway.NewEngine(threeway.Config{})
	result, err := engine.Run(batchID, nil, glResult.Rows, finResult.Rows, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range result.Flags {
		if f.IssueCode == models.IssueMissingInLedger {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected MISSING_IN_LEDGER, got %+v", result.Flags)
	}
}

func TestThreeWayOrphanInLedger(t *testing.T) {
	batchID := uuid.New()
	ledgerCSV := `_id,debitAccount,amount,creditAccount,referenceId,loanId,customerId,type,successful,createdAt,loan_id
abc,0000004420101,500,1.09e+10,orphanRef,x,c,PRINCIPAL,true,"December 4, 2024, 7:36 PM",999`

	ledgerResult, _ := ingestion.ParseLedger(batchID, strings.NewReader(ledgerCSV))
	engine := threeway.NewEngine(threeway.Config{})
	result, err := engine.Run(batchID, ledgerResult.Rows, nil, nil, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Flags) != 1 || result.Flags[0].IssueCode != models.IssueOrphanInLedger {
		t.Fatalf("expected ORPHAN_IN_LEDGER, got %+v", result.Flags)
	}
	var ev map[string]any
	_ = json.Unmarshal(result.Flags[0].EvidenceJSON, &ev)
	presence, _ := ev["presence"].(map[string]any)
	if presence["ledger"] != true {
		t.Fatalf("expected ledger presence in evidence")
	}
}
