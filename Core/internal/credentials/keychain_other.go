//go:build !darwin

package credentials

// newPlatformStore 在非 macOS 平台返回不可用存储。
func newPlatformStore(string) (SecretStore, error) {
	return UnavailableStore{}, nil
}

// NewKeychainStore 在非 macOS 平台返回不可用存储。
func NewKeychainStore(string) (SecretStore, error) {
	return UnavailableStore{}, nil
}
