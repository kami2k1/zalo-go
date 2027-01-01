package desktop

import zalo "github.com/kami2k1/zalo-api"

type inChatUIConfig = zalo.InChatSearchConfig

func inChatConfig() inChatUIConfig {
	if online != nil && online.c != nil {
		return online.c.InChatSearchConfig()
	}
	return (*zalo.Client)(nil).InChatSearchConfig()
}
