package messaging

var _ MessageHandlerWithReply[Query, QueryReply] = (*QueryHandlerTypedRouter)(nil)

// QueryHandlerTypedRouter routes queries to handlers with reply based on query type.
type QueryHandlerTypedRouter struct {
	MessageHandlerWithReplyTypedRouter[Query, QueryReply]
}

// NewQueryHandlerTypedRouter creates a new QueryHandlerTypedRouter.
func NewQueryHandlerTypedRouter() *QueryHandlerTypedRouter {
	return &QueryHandlerTypedRouter{
		MessageHandlerWithReplyTypedRouter: MessageHandlerWithReplyTypedRouter[Query, QueryReply]{
			byType: make(map[string][]MessageHandlerWithReply[Query, QueryReply]),
		},
	}
}
