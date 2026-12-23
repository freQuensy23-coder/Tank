package configtree

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"gopkg.in/yaml.v3"
)

type Pair struct {
	Key   string
	Value any
}

type Mapping []Pair

func (m Mapping) set(key string, value any) Mapping {
	for i := range m {
		if m[i].Key == key {
			m[i].Value = value
			return m
		}
	}
	return append(m, Pair{Key: key, Value: value})
}

func SafeLoadOrdered(data []byte) (any, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var root yaml.Node
	if err := decoder.Decode(&root); errors.Is(err, io.EOF) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var next yaml.Node
	if err := decoder.Decode(&next); err == nil {
		return nil, errors.New("expected a single document in the stream")
	} else if !errors.Is(err, io.EOF) {
		return nil, err
	}
	return orderedValue(&root)
}

func orderedValue(n *yaml.Node) (any, error) {
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil, nil
		}
		return orderedValue(n.Content[0])
	case yaml.AliasNode:
		return orderedValue(n.Alias)
	case yaml.SequenceNode:
		out := make([]any, len(n.Content))
		for i, item := range n.Content {
			value, err := orderedValue(item)
			if err != nil {
				return nil, err
			}
			out[i] = value
		}
		return out, nil
	case yaml.MappingNode:
		return orderedMapping(n)
	}
	return pythonValue(n)
}

func orderedMapping(n *yaml.Node) (any, error) {
	merged, own := Mapping{}, Mapping{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		keyNode, valueNode := n.Content[i], n.Content[i+1]
		if keyNode.Kind == yaml.ScalarNode && keyNode.Style == 0 && implicit(keyNode.Value) == "merge" {
			sources := []*yaml.Node{valueNode}
			if valueNode.Kind == yaml.SequenceNode {
				sources = valueNode.Content
			}
			for j := len(sources) - 1; j >= 0; j-- {
				value, err := orderedValue(sources[j])
				if err != nil {
					return nil, err
				}
				mapping, ok := value.(Mapping)
				if !ok {
					return nil, fmt.Errorf("YAML merge of a non-mapping at line %d", sources[j].Line)
				}
				for _, pair := range mapping {
					merged = merged.set(pair.Key, pair.Value)
				}
			}
			continue
		}
		name, err := pythonValue(keyNode)
		if err != nil {
			return nil, err
		}
		value, err := orderedValue(valueNode)
		if err != nil {
			return nil, err
		}
		own = own.set(key(name), value)
	}
	for _, pair := range own {
		merged = merged.set(pair.Key, pair.Value)
	}
	return merged, nil
}
