package config

import "github.com/freQuensy23-coder/Tank/internal/configtree"

func SafeLoad(data []byte) (any, error) { return configtree.SafeLoad(data) }
