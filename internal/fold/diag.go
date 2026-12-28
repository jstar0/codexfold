package fold

func NewFallbackObjectReader(a, b ObjectReader) ObjectReader { return fallbackObjectReader{a, b} }
