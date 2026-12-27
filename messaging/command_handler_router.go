package messaging

var (
	_ MessageHandler[Command]                        = (*CommandHandlerTypedRouter)(nil)
	_ MessageHandlerWithReply[Command, CommandReply] = (*CommandHandlerWithReplyTypedRouter)(nil)
)

// CommandHandlerTypedRouter routes commands to handlers based on command type.
type CommandHandlerTypedRouter struct {
	MessageHandlerTypedRouter[Command]
}

// CommandHandlerWithReplyTypedRouter routes commands to handlers with reply based on command type.
type CommandHandlerWithReplyTypedRouter struct {
	MessageHandlerWithReplyTypedRouter[Command, CommandReply]
}

// NewCommandHandlerTypedRouter creates a new CommandHandlerTypedRouter.
func NewCommandHandlerTypedRouter() *CommandHandlerTypedRouter {
	return &CommandHandlerTypedRouter{
		MessageHandlerTypedRouter: MessageHandlerTypedRouter[Command]{
			byType: make(map[string][]MessageHandler[Command]),
		},
	}
}

// NewCommandHandlerWithReplyTypedRouter creates a new CommandHandlerWithReplyTypedRouter.
func NewCommandHandlerWithReplyTypedRouter() *CommandHandlerWithReplyTypedRouter {
	return &CommandHandlerWithReplyTypedRouter{
		MessageHandlerWithReplyTypedRouter: MessageHandlerWithReplyTypedRouter[Command, CommandReply]{
			byType: make(map[string][]MessageHandlerWithReply[Command, CommandReply]),
		},
	}
}
