package authgateway

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"fmt"
	"io/ioutil"
	"math/big"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/golang-jwt/jwt/v4"
	"github.com/gorilla/securecookie"
	"github.com/gorilla/sessions"
	"github.com/hyperledger/fabric-sdk-go/pkg/core/config"
	"github.com/hyperledger/fabric-sdk-go/pkg/core/enrollment"
	"github.com/hyperledger/fabric-sdk-go/pkg/core/identity"
	"github.com/hyperledger/fabric-sdk-go/pkg/core/identity/identityprovider"
	"github.com/hyperledger/fabric-sdk-go/pkg/core/identity/x509identity"
	"github.com/hyperledger/fabric-sdk-go/pkg/core/identity/x509identity/x509provider"
	"github.com/hyperledger/fabric-sdk-go/pkg/core/identity/x509identity/digest"
)

func generateKeyPair() (*rsa.PrivateKey, *rsa.PublicKey) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		log.Println(err)
		return nil, nil
	}
	privateKeyBytes, err := x509.MarshalPKCS1PrivateKey(privateKey)
	if err != nil {
		log.Println(err)
		return nil, nil
	}

	publicKey, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	if err != nil {
		log.Println(err)
		return nil, nil
	}

	return privateKey, &rsa.PublicKey{N: privateKey.PublicKey.N, E: privateKey.PublicKey.E}
}

func getCertificate(privateKey *rsa.PrivateKey) (*x509.Certificate, error) {
	template := x509.Certificate{
		RawIssuer: pkix.Name{
			Organization: []string{"AuthGateway"},
		},
		NotBefore:             time.Now(),
		NotAfter:              time.Now().AddDate(0, 0, 365),
		SerialNumber:          big.NewInt(1),
		IsCA:                  true,
		ExtendedKeyUsage:      []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:              []string{"authgateway"},
		BasicConstraintsValid: true,
	}

	certDER, err := x509.CreateCertificate(rand.Reader, &template, &template, &privateKey.PublicKey, privateKey)
	if err != nil {
		return nil, err
	}

	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return nil, err
	}

	return cert, nil
}

func createIdentity() (string, error) {
	privateKey, publicKey := generateKeyPair()

	cert, err := getCertificate(privateKey)
	if err != nil {
		return "", err
	}

	var identity identity.Identity
	identitybytes, err := json.Marshal(cert)
	if err != nil {
		return "", err
	}

	identity, err = identityprovider.CreateX509Identity(identitybytes, "enrollment", "mynetwork", "mychannel", "mycert")
	if err != nil {
		return "", err
	}

	return identity.GetCert().ID, nil
}

func createConfig() (config.Config, error) {
	identityUser := identity.NewUser("user1", "enrollment", "mynetwork", "mychannel", "mycert")
	identityUserBytes, err := json.Marshal(identityUser)
	if err != nil {
		return config.Config{}, err
	}

	return config.ReadFromFile("fabric-config.txt"), nil
}

func createEnrollment(idp identityprovider.IdentityProvider, identityBytes []byte) (enrollment.Enrollment, error) {
	return idp.Enroll(identityBytes, "enrollment", "mynetwork", "mychannel", "mycert")
}

func createDigest(identityBytes []byte) (*digest.Digest, error) {
	return digest.NewDigest(identityBytes), nil
}

func createX509Provider(identityBytes []byte) (*x509provider.X509Provider, error) {
	return x509provider.NewX509Provider(identityBytes), nil
}

func createDigestProvider(identityBytes []byte) (*digestprovider.DigestProvider, error) {
	return digestprovider.NewDigestProvider(identityBytes), nil
}

func signJwt(token *jwt.Token, secret []byte) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"exp": time.Now().Add(time.Hour * 72).Unix(),
	}).SignedString(secret)
}

func validateToken(tokenString string) (*jwt.Token, error) {
	token, err := jwt.Parse(tokenString, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return []byte("mysecret"), nil
	})

	if err != nil {
		return nil, err
	}

	return token, nil
}

func createSessionStore() (*sessions.Manager, error) {
	return sessions.NewCookieStore([]byte("mysecret"))

}

var (
	once  sync.Once
	store sessions.Manager

	validator = validator.New()

	errInvalidEmail    = errors.New("invalid email")
	errInvalidPassword = errors.New("invalid password")

	// ErrInvalidCredentials represents an invalid username or password
	ErrInvalidCredentials = errors.New("invalid username or password")
)

func init() {
	once.Do(func() {
		defaultHTTPClient := &http.Client{
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			},
		}

		store = createSessionStore()
	})
}

func getStore() *sessions.Manager {
	once.Do(func() {
		init()
	})
	return store
}

func getValidator() *validator.Validate {
	return validator
}

func getHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
}

func loadFile(filePath string) ([]byte, error) {
	data, err := ioutil.ReadFile(filePath)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func getHTTPHeader(header string) http.Header {
	return http.Header{
		"Authorization": []string{header},
	}
}

func getCookieName() string {
	return "authgateway_session"
}

func getCookiePath() string {
	return "/"
}

func getCookieDomain() string {
	return "authgateway.com"
}

func getCookieSecure() bool {
	return true
}

func getCookieHTTPOnly() bool {
	return true
}

func generateUsername(username string, email string) string {
	return strings.ReplaceAll(strings.ToLower(email), ".", "")
}

func generatePassword(password string) []byte {
	return []byte(password)
}

func verifyPassword(password string, hashed []byte) (bool, error) {
	return cryptic.CompareHashAndPassword(hashed, []byte(password))
}

func generateHash(password string) ([]byte, error) {
	hash, err := cryptic.GenerateFromPassword([]byte(password), cryptic.DefaultHash)
	if err != nil {
		return nil, err
	}
	return hash, nil
}

func verifyPasswordHash(password string, hashed []byte) (bool, error) {
	return cryptic.CompareHashAndPassword(hashed, []byte(password)), nil
}

func generateJWT(token *jwt.Token, secret []byte) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"exp": time.Now().Add(time.Hour * 72).Unix(),
	}).SignedString(secret)
}