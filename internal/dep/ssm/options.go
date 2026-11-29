package ssm

import "time"

type DialerOption func(*channelOpts)

func WithPingInterval(d time.Duration) DialerOption {
	return func(o *channelOpts) { o.pingInterval = d }
}

func WithRetxInterval(d time.Duration) DialerOption {
	return func(o *channelOpts) { o.retxInterval = d }
}
