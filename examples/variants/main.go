// Variants: one variable picks which config struct gets loaded.
//
//	go run ./examples/variants                                    // MODE defaults to local
//	MODE=s3 S3_BUCKET=uploads go run ./examples/variants
//	MODE=gcs GCS_BUCKET=uploads GCS_PROJECT=acme go run ./examples/variants
//	MODE=ftp go run ./examples/variants                           // error: no such variant
package main

import (
	"fmt"
	"log"

	"github.com/DrainedElements/envision"
)

type Local struct {
	Dir string `default:"./data"`
}

type S3 struct {
	Bucket string
	Region string `default:"eu-north-1"`
}

type GCS struct {
	Bucket  string
	Project string
}

type Storage struct {
	Local *Local `variant:"local,disk"`
	S3    *S3    `variant:"s3" prefix:"S3"`
	GCS   *GCS   `variant:"gcs" prefix:"GCS"`
}

type Config struct {
	Storage Storage `env:"MODE" default:"local"`
}

func main() {
	cfg, err := envision.Load[Config]()
	if err != nil {
		log.Fatal(err)
	}
	switch s := cfg.Storage; {
	case s.Local != nil:
		fmt.Println("local storage in", s.Local.Dir)
	case s.S3 != nil:
		fmt.Printf("s3 bucket %s in %s\n", s.S3.Bucket, s.S3.Region)
	case s.GCS != nil:
		fmt.Printf("gcs bucket %s in project %s\n", s.GCS.Bucket, s.GCS.Project)
	}
}
