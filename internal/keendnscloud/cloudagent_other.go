//go:build !linux

package keendnscloud

import "context"

func resetCloudAgent(context.Context) (int, error) { return 0, nil }
