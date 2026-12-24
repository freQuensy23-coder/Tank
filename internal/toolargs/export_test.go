package toolargs

func IsReference(field string) bool { return fieldKind("", field) != "" }
