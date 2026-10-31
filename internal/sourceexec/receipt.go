package sourceexec

import "ur-backupos/internal/processwatch"

const MaxReceiptBytes = processwatch.MaxReceiptBytes

// Receipt is the common private supervisor-only process receipt, never backend commit.
type Receipt = processwatch.Receipt

func DecodeReceipt(data []byte, execution string, exit int) (Receipt, error) {
	r, err := processwatch.DecodeReceipt(data, execution, exit)
	if err != nil {
		return Receipt{}, ErrPlan
	}
	return r, nil
}
