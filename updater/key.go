package updater

// PublicKeyBase64 is the ed25519 public key release assets are signed with.
// The private half lives only in the MASH_POTATO_UPDATE_KEY repository secret
// (see tools/releasetool). It is a constant so a build flag cannot swap it.
const PublicKeyBase64 = "ji28xacuKUHOofUihfpN6VcDbHGuDSxA+YdAGJHmxKw="
