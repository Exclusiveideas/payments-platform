package testshops

import (
	"errors"
	"testing"
)

func TestCheckName(t *testing.T) {
	for name, want := range map[string]error{
		"Tola's Cakes": nil, "  Tola   Cakes ": nil, "Ọṣun Fabrics": nil, "Café 24": nil, "Bankole & Sons": nil,
		"Pineapple Stand": nil, "Global Goods": nil,

		"": ErrName, "x": ErrName, "1234": ErrName, "Cakes <b>": ErrName, "cakes.com/pay": ErrName,
		"Сakes": ErrName, // starts with a Cyrillic letter that looks like C
		"This name is much too long to fit on a sign": ErrName,

		"PayPal": ErrRealName, "Páy Pal": ErrRealName, "PAYPA1 help": ErrRealName, "G T Bank": ErrRealName,
		"Zenithbank": ErrRealName, "0pay": ErrRealName, "Apple": ErrRealName, "Flutter-wave": ErrRealName,
	} {
		if _, err := checkName(name); !errors.Is(err, want) {
			t.Errorf("%q: %v, want %v", name, err, want)
		}
	}
	if got, _ := checkName("  Tola   Cakes "); got != "Tola Cakes" {
		t.Errorf("got %q", got)
	}
}
