package testshops

import (
	"errors"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Problems with what a visitor typed.
var (
	ErrName = errors.New("use 2 to 40 letters, numbers and spaces for the shop's name")
	// ErrRealName is a guess, so the message says "looks like".
	ErrRealName = errors.New("that looks like a real company, please make something up")
)

// Someone could name a shop after a bank and send its payment link to people.
// This stops the lazy attempts. The real protection is the payment page: it says
// that the shop is made up, and has no box to type a card number in.
var (
	realNames = folded("paypal", "paystack", "flutterwave", "moniepoint", "palmpay", "gtbank", "guarantytrust",
		"interswitch", "mastercard", "whatsapp", "facebook", "instagram", "microsoft", "netflix", "amazon",
		"google", "binance", "coinbase", "dangote", "jumia", "muftau")
	// Short ones only count as a whole word, because they hide inside others.
	realWords = folded("visa", "verve", "uba", "opay", "kuda", "gtb", "cbn", "efcc", "mtn", "airtel", "dhl",
		"fedex", "apple", "stripe", "hsbc", "barclays", "revolut", "official", "verify", "verification")
)

func folded(names ...string) []string {
	for i, n := range names {
		names[i] = fold(n)
	}
	return names
}

// checkName tidies a shop's name, or says what is wrong with it.
func checkName(name string) (string, error) {
	name = strings.Join(strings.Fields(norm.NFC.String(name)), " ")
	if n := len([]rune(name)); n < 2 || n > 40 {
		return "", ErrName
	}
	letters := false
	for _, r := range name {
		// One alphabet only, because others have letters that look like ours.
		// Marks are part of Yoruba, Igbo and many other languages' letters.
		letter := unicode.Is(unicode.Latin, r)
		if !letter && !unicode.Is(unicode.Mn, r) && !strings.ContainsRune("0123456789 '’&-,!", r) {
			return "", ErrName
		}
		letters = letters || letter
	}
	if !letters {
		return "", ErrName
	}
	return name, CheckText(name)
}

// CheckText refuses words that make a test shop look like a real company.
func CheckText(text string) error {
	plain := fold(text)
	joined := strings.ReplaceAll(plain, " ", "")
	for _, n := range realNames {
		if strings.Contains(joined, n) {
			return ErrRealName
		}
	}
	for word := range strings.FieldsSeq(plain) {
		if strings.HasSuffix(word, "bank") {
			return ErrRealName
		}
		for _, w := range realWords {
			if word == w {
				return ErrRealName
			}
		}
	}
	return nil
}

// fold writes text the plainest way, so that "PayPal", "Páypal" and "PAYPA1" all
// come out the same. Anything that isn't a letter becomes a space.
func fold(text string) string {
	return strings.Map(func(r rune) rune {
		switch r = unicode.ToLower(r); r {
		case 'i', '1', '|':
			return 'l'
		case '0':
			return 'o'
		case '3':
			return 'e'
		case '4', '@':
			return 'a'
		case '5', '$':
			return 's'
		case '7':
			return 't'
		}
		switch {
		case unicode.Is(unicode.Mn, r):
			return -1
		case unicode.IsLetter(r):
			return r
		}
		return ' '
	}, norm.NFKD.String(text))
}
