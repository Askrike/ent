package entmain

import (
	"os"

	"github.com/Askrike/ent/extend"
	"github.com/Askrike/ent/internal/cli"
)

func Main(extensions ...extend.Extension) {
	os.Exit(cli.ExecuteWith(extensions))
}
