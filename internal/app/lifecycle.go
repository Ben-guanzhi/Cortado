package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

type Service interface {
	Close(context.Context) error
}

type NamedService struct {
	Name    string
	Service Service
}

type Lifecycle struct {
	once     sync.Once
	services []NamedService
	err      error
}

func NewLifecycle(services ...NamedService) *Lifecycle {
	return &Lifecycle{services: services}
}

func (l *Lifecycle) Close(ctx context.Context) error {
	l.once.Do(func() {
		for _, service := range l.services {
			if service.Service == nil {
				continue
			}
			if err := service.Service.Close(ctx); err != nil {
				l.err = errors.Join(l.err, fmt.Errorf("close %s: %w", service.Name, err))
			}
		}
		if err := ctx.Err(); err != nil {
			l.err = errors.Join(l.err, err)
		}
	})
	return l.err
}
