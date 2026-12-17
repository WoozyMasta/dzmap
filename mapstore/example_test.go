// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package mapstore_test

import (
	"context"
	"fmt"

	"github.com/woozymasta/dzmap/mapstore"

	"github.com/kolesa-team/go-webp/v2/webp"
)

// ExampleClient_Check lists a local OCI layout and previews a download.
// Use mapstore.Options{} for the public registry and the shared user cache.
func ExampleClient_Check() {
	opts, cleanup := exampleStore()
	defer cleanup()

	client, err := mapstore.New(opts)
	if err != nil {
		panic(err)
	}

	ctx := context.Background()

	names, err := client.List(ctx)
	if err != nil {
		panic(err)
	}

	for _, name := range names {
		plan, err := client.Check(ctx, name, mapstore.Topographic)
		if err != nil {
			panic(err)
		}

		count, _ := plan.DownloadSize()
		fmt.Printf("%s: missing blobs = %d\n", name, count)
	}

	// Output:
	// utes: missing blobs = 1
}

// ExampleClient_Pull installs only terrain tiles and decodes the overview tile.
// For published maps, use mapstore.Options{Datasets: "none"} and a name from Client.List.
func ExampleClient_Pull() {
	opts, cleanup := exampleStore()
	defer cleanup()

	opts.Datasets = "none"

	client, err := mapstore.New(opts)
	if err != nil {
		panic(err)
	}

	world, err := client.Pull(context.Background(), "utes", mapstore.Topographic)
	if err != nil {
		panic(err)
	}

	tile, err := world.OpenTile(mapstore.Topographic, 0, 0, 0)
	if err != nil {
		panic(err)
	}

	defer func() { _ = tile.Close() }()

	img, err := webp.Decode(tile, nil)
	if err != nil {
		panic(err)
	}

	fmt.Println(world.Name, img.Bounds().Size())

	// Output:
	// utes (16,16)
}
