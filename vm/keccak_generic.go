//go:build !amd64 || purego

package vm

import "github.com/ethereum/go-ethereum/common"

func fixedKeccak([]byte, *common.Hash) bool { return false }
