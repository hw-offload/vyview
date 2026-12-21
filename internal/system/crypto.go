package system

import (
	"io/fs"
	"strings"
)

type CryptoEngineKind uint8

const (
	CryptoSoftware CryptoEngineKind = iota + 1
	CryptoX86
	CryptoARM
	CryptoCCP
	CryptoQAT
	CryptoCAAM
)

type CryptoEngine struct {
	Kind    CryptoEngineKind
	Drivers int
}

func readCryptoEngines(root fs.FS) []CryptoEngine {
	seen := make(map[string]bool)
	counts := [CryptoCAAM + 1]int{}
	var driver string
	var internal, failed bool
	add := func() {
		if !internal && !failed && driver != "" && !seen[driver] {
			if kind := cryptoDriverKind(driver); kind != 0 {
				seen[driver] = true
				counts[kind]++
			}
		}
		driver, internal, failed = "", false, false
	}
	for line := range strings.SplitSeq(readFileString(root, "proc/crypto"), "\n") {
		if strings.TrimSpace(line) == "" {
			add()
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(key) {
		case "driver":
			driver = value
		case "internal":
			internal = value == "yes"
		case "selftest":
			failed = value == "failed"
		}
	}
	add()
	var engines []CryptoEngine
	for kind := CryptoSoftware; kind <= CryptoCAAM; kind++ {
		if counts[kind] > 0 {
			engines = append(engines, CryptoEngine{Kind: kind, Drivers: counts[kind]})
		}
	}
	return engines
}

func cryptoDriverKind(driver string) CryptoEngineKind {
	for part := range strings.FieldsFuncSeq(driver, func(r rune) bool {
		return r == '-' || r == '_' || r == '(' || r == ')' || r == ','
	}) {
		switch part {
		case "caam":
			return CryptoCAAM
		case "qat":
			return CryptoQAT
		case "ccp":
			return CryptoCCP
		case "aesni", "vaes":
			return CryptoX86
		case "ce":
			return CryptoARM
		}
	}
	if strings.HasSuffix(driver, "-generic") {
		return CryptoSoftware
	}
	return 0
}
