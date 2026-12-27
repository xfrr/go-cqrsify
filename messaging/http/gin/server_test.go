package messaginggin_test

import (
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/xfrr/go-cqrsify/messaging"
	messaginghttp "github.com/xfrr/go-cqrsify/messaging/http"
	messaginggin "github.com/xfrr/go-cqrsify/messaging/http/gin"
)

func TestGinServers_OptionsAndLifecycle(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	cmdBus := messaging.NewInMemoryCommandBus()
	cmdHandler := messaginghttp.NewCommandHandler(cmdBus)
	cmdSrv := messaginggin.NewCommandServer(
		cmdHandler,
		gin.New(),
		messaginggin.WithRoute("/api/commands"),
		messaginggin.WithReadTimeout(2*time.Second),
		messaginggin.WithReadHeaderTimeout(time.Second),
		messaginggin.WithWriteTimeout(2*time.Second),
		messaginggin.WithIdleTimeout(5*time.Second),
	)
	require.NoError(t, cmdSrv.Shutdown(t.Context()))
	require.NoError(t, cmdSrv.Close())

	qryBus := messaging.NewInMemoryQueryBus()
	qryHandler := messaginghttp.NewQueryHandler(qryBus)
	qrySrv := messaginggin.NewQueryServer(
		qryHandler,
		gin.New(),
		messaginggin.WithRoute("/api/queries"),
	)
	require.NoError(t, qrySrv.Shutdown(t.Context()))
	require.NoError(t, qrySrv.Close())
}
