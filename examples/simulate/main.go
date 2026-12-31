// Command simulate exchanges two messages across an impaired V.23 line.
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	bt "baudtone"
	"baudtone/simulation"
)

func main() {
	a, err := bt.New(bt.Config{Standard: bt.V23, Role: bt.Originate})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()
	b, err := bt.New(bt.Config{Standard: bt.V23, Role: bt.Answer})
	if err != nil {
		log.Fatal(err)
	}
	defer b.Close()
	line, err := simulation.NewLine(simulation.Config{
		Delay: 30 * time.Millisecond, SNR: 25, AttenuationDB: 12,
		FrequencyShift: 2, Codec: simulation.PCMA, Seed: 42,
	})
	if err != nil {
		log.Fatal(err)
	}
	result, err := simulation.Run(context.Background(), simulation.Call{
		Originator: a, Answerer: b, Line: line, Payload: []byte("hello"), Reply: []byte("hello back"),
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Caller received %q, answerer received %q in %v of audio\n",
		result.ReceivedByOriginator, result.ReceivedByAnswerer, result.Duration)
}
