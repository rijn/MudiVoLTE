// dspcheck opens the voice graph with no call up and closes it again: a
// check that this router's kernel module, audio channel and DSP take it.
package main

import (
	"fmt"
	"os"

	"github.com/xarvel/MudiVoLTE/src/imsd/dspvoice"
)

func main() {
	vsid := uint32(dspvoice.VSIDSim1)
	if len(os.Args) > 1 && os.Args[1] == "2" {
		vsid = dspvoice.VSIDSim2
	}
	log := func(f string, a ...any) { fmt.Printf(f+"\n", a...) }
	g, err := dspvoice.OpenGraph(vsid, log)
	if err != nil {
		fmt.Println("open:", err)
		os.Exit(1)
	}
	if err := g.Close(); err != nil {
		fmt.Println("close:", err)
		os.Exit(1)
	}
	fmt.Println("ok: opened and closed cleanly")
}
