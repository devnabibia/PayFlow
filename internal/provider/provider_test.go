package provider

import (
	"context"
	"fmt"
	"testing"
)

func TestParseDarajaCallbackSuccess(t *testing.T) {
	body := []byte(`{"Body":{"stkCallback":{"MerchantRequestID":"29115-34620561-1","CheckoutRequestID":"ws_CO_191220191020363925",
	"ResultCode":0,"ResultDesc":"The service request is processed successfully.",
	"CallbackMetadata":{"Item":[{"Name":"Amount","Value":1500.50},{"Name":"MpesaReceiptNumber","Value":"NLJ7RT61SV"},
	{"Name":"TransactionDate","Value":20191219102115},{"Name":"PhoneNumber","Value":254708374149}]}}}}`)
	cb, err := parseDarajaCallback(body)
	if err != nil {
		t.Fatal(err)
	}
	if cb.Status != StatusSucceeded || cb.Ref != "ws_CO_191220191020363925" || cb.Receipt != "NLJ7RT61SV" {
		t.Errorf("unexpected callback: %+v", cb)
	}
	if cb.Amount != 150050 {
		t.Errorf("amount = %d minor units, want 150050 (KES 1500.50)", cb.Amount)
	}
}

func TestParseDarajaCallbackFailure(t *testing.T) {
	body := []byte(`{"Body":{"stkCallback":{"MerchantRequestID":"1","CheckoutRequestID":"ws_CO_1","ResultCode":1032,"ResultDesc":"Request cancelled by user"}}}`)
	cb, err := parseDarajaCallback(body)
	if err != nil {
		t.Fatal(err)
	}
	if cb.Status != StatusFailed || cb.Reason == "" {
		t.Errorf("unexpected callback: %+v", cb)
	}
}

func TestParseDarajaCallbackInvalid(t *testing.T) {
	for _, b := range []string{`not json`, `{}`, `{"Body":{"stkCallback":{"ResultCode":0}}}`} {
		if _, err := parseDarajaCallback([]byte(b)); err == nil {
			t.Errorf("%q should be rejected", b)
		}
	}
}

func TestMPesaValidate(t *testing.T) {
	m := NewMPesa(MPesaConfig{})
	ok := func(kind string, amt int64, dest string) bool { return m.Validate(kind, amt, dest) == nil }
	if !ok("collection", 150000, "254712345678") {
		t.Error("valid request rejected")
	}
	if ok("payout", 150000, "254712345678") {
		t.Error("payouts must be rejected")
	}
	if ok("collection", 150050, "254712345678") {
		t.Error("fractional shillings must be rejected")
	}
	if ok("collection", 150000, "0712345678") {
		t.Error("non-254 msisdn must be rejected")
	}
	if ok("collection", 99, "254712345678") || ok("collection", 25_000_100, "254712345678") {
		t.Error("out-of-range amounts must be rejected")
	}
}

// 9999 must be immune to the random failure knobs so demos are deterministic.
func TestSim_9999IsAlwaysSuccessful(t *testing.T) {
	cfg := SimConfig{FailRate: 1, DropRate: 1, DuplicateRate: 1} // everything random would fail
	for _, name := range []string{"mpesa", "bank"} {
		s := NewSim(name, cfg, "") // no callback URL: we only inspect the outcome
		dest := "254712349999"
		if name == "bank" {
			dest = "123456789999"
		}
		for i := 0; i < 50; i++ {
			res, err := s.Collect(context.Background(), InitRequest{PaymentID: fmt.Sprint(i), Amount: 100000, Currency: "KES", Destination: dest})
			if err != nil {
				t.Fatal(err)
			}
			st, _ := s.Status(context.Background(), res.Ref)
			if st.Status != StatusSucceeded {
				t.Fatalf("%s #%d: %v, want succeeded despite FailRate=1", name, i, st.Status)
			}
		}
	}
	// ...whereas an ordinary number does fail under FailRate=1
	s := NewSim("bank", cfg, "")
	res, _ := s.Collect(context.Background(), InitRequest{PaymentID: "x", Amount: 100000, Currency: "KES", Destination: "123456785555"})
	if st, _ := s.Status(context.Background(), res.Ref); st.Status != StatusFailed {
		t.Errorf("control: ordinary destination should fail at FailRate=1, got %v", st.Status)
	}
}
