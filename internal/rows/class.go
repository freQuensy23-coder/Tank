package rows

func (c EventClass) Name() string {
	if c == ClassShock {
		return "SHOCK"
	}
	return string(c)
}

func ClassNamed(name string) EventClass {
	if name == ClassShock.Name() {
		return ClassShock
	}
	return EventClass(name)
}
