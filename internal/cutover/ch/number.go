package ch

import (
	"strconv"
	"strings"
)

const (
	priceScale  = 18
	squareScale = 36
	digitLimit  = 76

	numberPattern = `'^[+-]?([0-9]+[.]?[0-9]*|[.][0-9]+)([eE][+-]?[0-9]+)?$'`
	exponentLimit = "400"
)

func isNumber(text string) string {
	return "match(ifNull(" + text + ", ''), " + numberPattern + ")"
}

func decimal(text string, scale int) string {
	return "if(" + isNumber(text) + ", " + roundedDecimal(plainText("assumeNotNull("+text+")"), scale) + ", NULL)"
}

func plainText(text string) string {
	exponent := "ifNull(toInt64OrNull(replaceOne(extract(" + text + ", '[eE](.*)$'), '+', '')), " +
		"if(position(" + text + ", '-', 2) > 0, -" + exponentLimit + ", " + exponentLimit + "))"
	digits := "extract(" + text + ", '^[+-]?([0-9]*)')"
	fraction := "extract(" + text + ", '^[+-]?[0-9]*[.]([0-9]*)')"
	shifted := "arrayElement(arrayMap((digits, point) -> concat(if(startsWith(" + text + ", '-'), '-', ''), multiIf(" +
		"point <= 0, concat('0.', repeat('0', toUInt64(-point)), digits), " +
		"point >= length(digits), concat(digits, repeat('0', toUInt64(point - length(digits)))), " +
		"concat(substring(digits, 1, point), '.', substring(digits, point + 1)))), " +
		"[concat(" + digits + ", " + fraction + ")], " +
		"[toInt64(length(" + digits + ") + greatest(-" + exponentLimit + ", least(" + exponentLimit + ", " + exponent + ")))]), 1)"
	return "if(positionCaseInsensitive(" + text + ", 'e') = 0, " + text + ", " + shifted + ")"
}

func roundedDecimal(plain string, scale int) string {
	places := strconv.Itoa(scale)
	kept := "toDecimal256OrNull(whole, " + places + ")"
	rest := "trimRight(substring(splitByChar('.', whole)[2], " + strconv.Itoa(scale+1) + "), '0')"
	last := "substring(splitByChar('.', whole)[2], " + places + ", 1)"
	unit := "toDecimal256('0." + strings.Repeat("0", scale-1) + "1', " + places + ")"
	up := "(" + rest + " > '5' OR " + rest + " = '5' AND " + last + " IN ('1', '3', '5', '7', '9'))"
	return "arrayElement(arrayMap(whole -> if(" + up + ", " + kept + " + if(startsWith(whole, '-'), -" + unit + ", " + unit + "), " + kept + "), [" + plain + "]), 1)"
}

func numberReason(text string) string {
	return "if(" + isNumber(text) + ", '" + reasonTooLarge + "', '" + reasonNotNumber + "')"
}

func wholeNumber(text string) string {
	return "toUInt32OrNull(replaceRegexpOne(" + text + ", '[.]0+$', ''))"
}
