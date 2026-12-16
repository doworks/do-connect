package handlers

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWebhookURLsRefuseNonPublicRanges(t *testing.T) {
	for _, host := range []string{"0.1.2.3", "100.64.0.1", "100.127.255.254", "198.18.0.1", "198.19.255.1", "[64:ff9b::a9fe:a9fe]", "[::ffff:100.64.0.1]", "127.0.0.1", "10.0.0.1", "169.254.169.254"} {
		assert.Error(t, validateWebhookURL("http://"+host+"/hook"), host)
		_, err := SSRFSafeDialer()(context.Background(), "tcp", host+":80")
		assert.Error(t, err, host)
	}
	for _, host := range []string{"100.128.0.1", "198.20.0.1", "8.8.8.8", "[2001:4860:4860::8888]"} {
		assert.NoError(t, validateWebhookURL("https://"+host+"/hook"), host)
	}
}
