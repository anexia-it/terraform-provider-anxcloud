package anxcloud

import (
	"context"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/anexia-it/terraform-provider-anxcloud/anxcloud/testutils/environment"
	"go.anx.io/go-anxcloud/pkg/client"
	"go.anx.io/go-anxcloud/pkg/core/tags"
	"go.anx.io/go-anxcloud/pkg/ipam/address"
	"go.anx.io/go-anxcloud/pkg/ipam/prefix"
	testutil "go.anx.io/go-anxcloud/pkg/utils/test"
	"go.anx.io/go-anxcloud/pkg/vlan"
	"go.anx.io/go-anxcloud/pkg/vsphere"
)

func TestMain(m *testing.M) {
	testutil.Seed(time.Now().UnixNano())

	//pre cleanup
	cleanupEnvironment()

	// setup test environment
	var env *environment.Info
	var err error

	env, err = environment.InitEnvironment()
	if err != nil {
		log.Fatalf("could not setup environment: %s", err.Error())
	}

	// run tests
	exitCode := m.Run()

	// post cleanup
	err = env.CleanUp()
	if err != nil {
		log.Fatalf("could not clean up environment: %s", err.Error())
	}
	os.Exit(exitCode)
}

func cleanupEnvironment() {
	_, hasToken := os.LookupEnv("ANEXIA_TOKEN")
	if !hasToken {
		return
	}

	//cleanup enabled
	val, _ := os.LookupEnv("ANX_PRE_CLEANUP_ENVIRONMENT")
	if val != "enabled" {
		return
	}

	ctx := context.Background()

	// Init client
	c, err := client.New(client.TokenFromEnv(false))
	if err != nil {
		log.Fatalf("could not int client: %s", err.Error())
		return
	}

	//run cleanups
	cleanupTags(ctx, c)
	cleanupVMs(ctx, c)
	cleanupPrefixes(ctx, c)
	cleanupIP(ctx, c)
	cleanupVLANs(ctx, c)
}

func cleanupVMs(ctx context.Context, c client.Client) {
	api := vsphere.NewAPI(c)
	vms, err := api.VMList().Get(ctx, 1, 100)
	if err != nil {
		log.Fatalf("could not List VMs: %s", err.Error())
	}

	deletedVMs := map[string]bool{}
	for _, vm := range vms {
		if strings.Contains(vm.Name, "terraform-test") {
			task, err := api.Provisioning().VM().Deprovision(ctx, vm.Identifier, false)
			if err != nil {
				log.Fatalf("could not delete VM '%s' %s", vm.Name, err.Error())
			}
			deletedVMs[task.Identifier] = true
		}
	}

	//wait for vms to be deleted
	start := time.Now()
	for {
		if time.Since(start) > time.Minute*10 {
			log.Fatal("could not cleanup VMs after 10min")
		}

		if len(deletedVMs) == 0 {
			return
		}

		time.Sleep(time.Second * 10)

		for vm := range deletedVMs {
			progress, err := api.Provisioning().Progress().Get(ctx, vm)
			if err != nil {
				log.Fatalf("could not get task progress '%s' %s",
					vm, err.Error())
			}
			if progress.Progress == 100 {
				delete(deletedVMs, vm)
			}
		}

	}
}

func cleanupTags(ctx context.Context, c client.Client) {
	api := tags.NewAPI(c)

	serviceID := "ff543fc08b3149ee9a8c50ee018b15a6" //VMs

	tags, err := api.List(ctx, 1, 100, "",
		serviceID, "", "", false)
	if err != nil {
		log.Fatalf("could not List Tags: %s", err.Error())
		return
	}

	for _, tag := range tags {
		err = api.Delete(ctx, tag.Identifier, serviceID)
		if err != nil {
			log.Fatalf("could not delete tag '%s' %s",
				tag.Identifier, err.Error())
			return
		}
	}
}

func cleanupPrefixes(ctx context.Context, c client.Client) {
	prefixAPI := prefix.NewAPI(c)

	//get all
	prefixes, err := prefixAPI.List(ctx, 1, 100, "")
	if err != nil {
		log.Fatalf("could not List prefixes: %s", err.Error())
		return
	}

	//delete
	for _, p := range prefixes {
		cleanupPrefix(ctx, p, prefixAPI)
	}
}

func cleanupPrefix(ctx context.Context, prefix prefix.Summary,
	prefixAPI prefix.API) {

	inf, err := prefixAPI.Get(ctx, prefix.ID)
	if err != nil {
		return
	}

	//only consider active prefixes
	if inf.Status != "Active" {
		return
	}

	wl := map[string]any{
		"tf-acc-test":    struct{}{},
		"tf-acc-tags":    struct{}{},
		"terraform-test": struct{}{},
	}

	for k := range wl {
		if strings.HasPrefix(prefix.CustomerDescription, k) {
			err := prefixAPI.Delete(ctx, prefix.ID)
			if err == nil {
				log.Printf("deleted prefix %s", prefix.CustomerDescription)
			} else {
				log.Fatalf("could not delete prefix '%s'. %s",
					prefix.CustomerDescription, err.Error())
			}
			return
		}
	}
}

func cleanupIP(ctx context.Context, c client.Client) {
	ipam := address.NewAPI(c)
	addresses, err := ipam.List(ctx, 1, 10, "10.0.0.3")
	if err != nil {
		log.Fatalf("could not List IPs %s", err.Error())
	}

	//IP not found -> exit
	if len(addresses) != 1 {
		return
	}

	//IP found, start cleanup
	addr := addresses[0]
	err = ipam.Delete(ctx, addr.ID)
	if err != nil {
		log.Fatalf("could not Delete IP %s", err.Error())
	}

	//wait for IP to be deleted
	start := time.Now()
	for {

		//max wait time 10min
		if time.Since(start) > time.Minute*10 {
			log.Fatal("could not cleanupIP after 10min")
		}

		//check every 10sec
		time.Sleep(time.Second * 10)

		addresses, err := ipam.List(ctx, 1, 10, "10.0.0.3")
		if err != nil {
			log.Fatalf("could not check IP: %s", err.Error())
		}

		if len(addresses) == 0 {
			return
		}
	}
}

func cleanupVLANs(ctx context.Context, c client.Client) {
	api := vlan.NewAPI(c)

	vlans, err := api.List(ctx, 1, 1000, "")
	if err != nil {
		log.Fatalf("could not list VLANs: %s", err.Error())
	}

	for _, vlan := range vlans {
		if vlan.CustomerDescription == "tf-acc-test" ||
			strings.Contains(vlan.CustomerDescription, "vlan acceptance tests") {
			err = api.Delete(ctx, vlan.Identifier)
			if err != nil {
				log.Fatalf("could not Delete VLAN %s %s",
					vlan.Identifier, err.Error())
			}
		}
	}
}
