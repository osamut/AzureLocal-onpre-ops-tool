package azure

import (
	"context"
	"errors"
)

// Named lists the resources MOC records are compared with. Any failed list is an error: judging with a
// partial list would offer records of existing resources for deletion.
func (m *Manager) Named(ctx context.Context) (machines, nics, disks []Item, err error) {
	if m.Mock {
		return []Item{}, []Item{}, []Item{}, nil
	}
	sub := m.Config().Subscription
	if sub == "" {
		return nil, nil, nil, errors.New("サブスクリプション ID を設定してください")
	}
	tok, _, err := m.AccessToken(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	if machines, err = m.list(ctx, tok, sub, "Microsoft.HybridCompute/machines", "2024-07-10"); err != nil {
		return nil, nil, nil, err
	}
	if nics, err = m.list(ctx, tok, sub, "Microsoft.AzureStackHCI/networkInterfaces", "2024-01-01"); err != nil {
		return nil, nil, nil, err
	}
	disks, err = m.list(ctx, tok, sub, "Microsoft.AzureStackHCI/virtualHardDisks", "2024-01-01")
	if err != nil {
		return nil, nil, nil, err
	}
	return machines, nics, disks, nil
}
