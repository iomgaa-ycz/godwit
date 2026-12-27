package filekit

func SetCreateTempRemoveForTest(remove func(string) error) func() {
	previous := removeCreateTemp
	removeCreateTemp = remove
	return func() { removeCreateTemp = previous }
}
