//go:build deps

package deps

import (
	_ "github.com/andybalholm/cascadia"
	_ "github.com/cloudwego/eino-ext/components/model/agenticopenai"
	_ "github.com/cloudwego/eino/adk"
	_ "github.com/containerd/errdefs"
	_ "github.com/dlclark/regexp2"
	_ "github.com/gorilla/websocket"
	_ "github.com/klauspost/compress/zstd"
	_ "github.com/moby/moby/api/types/container"
	_ "github.com/moby/moby/client"
	_ "github.com/mymmrac/telego"
	_ "github.com/openai/openai-go/v3"
	_ "github.com/spf13/cobra"
	_ "github.com/yuin/goldmark"
	_ "golang.org/x/net/html"
	_ "golang.org/x/sync/errgroup"
	_ "golang.org/x/sync/semaphore"
	_ "golang.org/x/text/cases"
	_ "gopkg.in/yaml.v3"
)
