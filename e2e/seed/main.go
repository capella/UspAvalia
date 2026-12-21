// Command seed prepares the database the end-to-end tests run against: one
// professor teaching one discipline, no comments, and a login token that
// stands in for the link a user would receive by email. It can be run again
// on a database it has already prepared.
package main

import (
	"log"
	"os"
	"time"
	"uspavalia/internal/config"
	"uspavalia/internal/database"
	"uspavalia/internal/models"

	"github.com/spf13/viper"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatalf("usage: %s <config file>", os.Args[0])
	}
	viper.SetConfigFile(os.Args[1])
	if err := viper.ReadInConfig(); err != nil {
		log.Fatal(err)
	}
	db, err := database.Initialize(config.Load())
	if err != nil {
		log.Fatal(err)
	}

	unit := models.Unit{ID: 1, Name: "Instituto de Matemática e Estatística"}
	discipline := models.Discipline{ID: 1, Name: "Introdução à Computação", Code: "MAC0110", UnitID: 1}
	professor := models.Professor{ID: 1, Name: "Professora de Teste", UnitID: 1}
	// The tests open this page as /ver/1
	classProfessor := models.ClassProfessor{ID: 1, ClassID: 1, ProfessorID: 1}
	for _, record := range []interface{}{&unit, &discipline, &professor, &classProfessor} {
		if err := db.FirstOrCreate(record).Error; err != nil {
			log.Fatal(err)
		}
	}

	if err := db.Where("1 = 1").Delete(&models.Comment{}).Error; err != nil {
		log.Fatal(err)
	}

	token := models.LoginToken{
		Token:     "e2e-login-token",
		EmailHash: "e2e-user",
		ExpiresAt: time.Now().Add(time.Hour),
	}
	if err := db.Where("token = ?", token.Token).Delete(&models.LoginToken{}).Error; err != nil {
		log.Fatal(err)
	}
	if err := db.Create(&token).Error; err != nil {
		log.Fatal(err)
	}
}
