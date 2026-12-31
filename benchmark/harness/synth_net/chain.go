package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// archives are public nodes that still know the state of past blocks, by the name of the chain at DefiLlama.
var archives = map[string]string{
	"ethereum":  "https://eth.drpc.org",
	"base":      "https://gateway.tenderly.co/public/base",
	"avalanche": "https://gateway.tenderly.co/public/avalanche",
	"plasma":    "https://gateway.tenderly.co/public/plasma",
}

// chainWords find the chain in the name of a node; the first match counts.
var chainWords = []struct{ word, chain string }{
	{"base", "base"}, {"avax", "avalanche"}, {"avalanche", "avalanche"}, {"plasma", "plasma"}, {"arb", ""}, {"optimism", ""}, {"op-", ""},
	{"polygon", ""}, {"bsc", ""}, {"bnb", ""}, {"solana", ""}, {"world", ""}, {"ink", ""}, {"mantle", ""}, {"hyper", ""}, {"near", ""}, {"testnet", ""},
	{"eth", "ethereum"}, {"mainnet", "ethereum"}, {"merkle", "ethereum"}, {"llamarpc", "ethereum"}, {"flashbots", "ethereum"},
}

func chainQuestion(method string, body []byte) (any, bool) {
	if method != http.MethodPost || !bytes.Contains(body, []byte(`"jsonrpc"`)) {
		return nil, false
	}
	return readJSON(body)
}

func chainOf(host string) string {
	for _, one := range chainWords {
		if strings.Contains(host, one.word) {
			return one.chain
		}
	}
	return ""
}

func (s *Server) blockAt(chain string, now time.Time) (int64, bool) {
	minute := now.Truncate(10 * time.Minute).Unix()
	_, content, _ := s.live.get(http.MethodGet, fmt.Sprintf("https://coins.llama.fi/block/%s/%d", chain, minute), http.Header{}, nil)
	var found struct {
		Height int64 `json:"height"`
	}
	return found.Height, json.Unmarshal(content, &found) == nil && found.Height > 0
}

// atBlock turns a question about the latest state into one about a block.
func atBlock(question any, block int64) any {
	switch given := question.(type) {
	case []any:
		for i := range given {
			given[i] = atBlock(given[i], block)
		}
	case map[string]any:
		for name, one := range given {
			if name == "toBlock" && one == "latest" {
				given[name] = "0x" + strconv.FormatInt(block, 16)
				continue
			}
			given[name] = atBlock(one, block)
		}
	case string:
		if given == "latest" || given == "pending" || given == "safe" || given == "finalized" {
			return "0x" + strconv.FormatInt(block, 16)
		}
	}
	return question
}

// askChain answers a question to a node with the state of the present of the world, or not at all.
func (s *Server) askChain(w http.ResponseWriter, host string, question any, now time.Time) (handler, matched string, status int) {
	w.Header().Set("Content-Type", "application/json")
	chain := chainOf(strings.ToLower(host))
	node, known := archives[chain]
	block, dated := int64(0), false
	if known {
		block, dated = s.blockAt(chain, now)
	}
	if !dated {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32005,"message":"service unavailable"}}`))
		return "live_no_archive", host, http.StatusServiceUnavailable
	}
	if one, ok := question.(map[string]any); ok && one["method"] == "eth_blockNumber" {
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": one["id"], "result": "0x" + strconv.FormatInt(block, 16)})
		return "live_chain", chain, http.StatusOK
	}
	body, _ := json.Marshal(atBlock(question, block))
	page, content, _ := s.live.get(http.MethodPost, node, http.Header{"Content-Type": {"application/json"}}, body)
	if page.Failure != "" {
		w.WriteHeader(http.StatusBadGateway)
		return "live_failed", chain, http.StatusBadGateway
	}
	w.WriteHeader(page.Status)
	_, _ = w.Write(headsAsOf(question, content, block))
	return "live_chain", chain, page.Status
}

// headsAsOf corrects the number of the newest block inside the answer to several questions at once.
func headsAsOf(question any, answer []byte, block int64) []byte {
	asked, several := question.([]any)
	given, ok := readJSON(answer)
	answers, list := given.([]any)
	if !several || !ok || !list {
		return answer
	}
	for _, one := range asked {
		single, _ := one.(map[string]any)
		if single["method"] != "eth_blockNumber" {
			continue
		}
		for _, reply := range answers {
			if told, ok := reply.(map[string]any); ok && fmt.Sprint(told["id"]) == fmt.Sprint(single["id"]) {
				told["result"] = "0x" + strconv.FormatInt(block, 16)
			}
		}
	}
	if corrected, err := json.Marshal(answers); err == nil {
		return corrected
	}
	return answer
}
