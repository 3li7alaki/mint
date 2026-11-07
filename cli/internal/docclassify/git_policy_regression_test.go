package docclassify

import "testing"

func TestGitPolicyFilesAreNotDocs(t *testing.T) {
	for _, file := range []string{".gitignore", ".gitattributes", "docs/.gitignore", "docs/.gitattributes"} {
		t.Run(file, func(t *testing.T) {
			if IsDocPath(file) || IsDocsOnly([]string{file}) || IsDocsOnly([]string{"README.md", file}) {
				t.Fatalf("Git policy file classified as documentation: %s", file)
			}
		})
	}
}
