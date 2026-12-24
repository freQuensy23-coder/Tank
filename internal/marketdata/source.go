package marketdata

import "strings"

const (
	restPrefix     = "rest:"
	streamPrefix   = "ws:"
	receivedSuffix = "@received"

	OIBinance        = "binance.usdm.openInterest"
	OIBinanceHistory = "binance.usdm.openInterestHist"
	OIOKX            = "okx.swap.open-interest"
	OIBybit          = "bybit.linear.open-interest"
	OIHyperliquid    = "hyperliquid.perp.ctx"
)

type SourcePath string

func RestSource(path string, received bool) SourcePath {
	return sourcePath(restPrefix+path, received)
}

func StreamSource(channel string, received bool) SourcePath {
	return sourcePath(streamPrefix+channel, received)
}

func sourcePath(text string, received bool) SourcePath {
	if received {
		text += receivedSuffix
	}
	return SourcePath(text)
}

func (s SourcePath) Received() bool { return strings.HasSuffix(string(s), receivedSuffix) }

func (s SourcePath) Path() string {
	_, path, _ := strings.Cut(strings.TrimSuffix(string(s), receivedSuffix), ":")
	return path
}
